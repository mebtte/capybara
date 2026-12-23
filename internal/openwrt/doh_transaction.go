package openwrt

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"time"

	"capybara/internal/doh"
)

type dohTransaction struct {
	Before, After dohImage
	Preparing     bool
	Fresh         bool
	Committed     bool
}

var dohWrites = make(chan struct{}, 1)

func (c *Client) RecoverDoH(ctx context.Context) error {
	return c.withDoHLock(ctx, nil)
}

func (c *Client) ApplyDoH(ctx context.Context, cmd doh.Command) error {
	if !cmd.Valid() {
		return doh.ErrInvalid
	}
	return c.withDoHLock(ctx, &cmd)
}

func (c *Client) withDoHLock(ctx context.Context, cmd *doh.Command) error {
	select {
	case dohWrites <- struct{}{}:
		defer func() { <-dohWrites }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if _, err := os.Lstat(c.dohPath(dohJournal)); errors.Is(err, os.ErrNotExist) && cmd == nil {
		return nil
	}
	unlock, err := c.lockDeviceDHCP(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if unlock != nil {
			unlock()
		}
	}()
	if err := c.recoverDoH(ctx); err != nil {
		if cmd == nil {
			return err
		}
		return errors.Join(doh.ErrRecovery, err)
	}
	if cmd == nil {
		return nil
	}
	snapshot, err := c.readDoH(ctx)
	if err != nil {
		return err
	}
	if Revision(snapshot) != cmd.Revision {
		return doh.ErrChanged
	}
	before, err := snapshot.Image.settings()
	if err != nil {
		return err
	}
	install := cmd.Action == "install"
	if cmd.Action == "disable" && !before.Enabled || cmd.Action == "apply" && before.Enabled && !cmd.Config.Enabled ||
		install && len(snapshot.Missing) == 0 || !install && len(snapshot.Missing) > 0 && cmd.Action != "disable" {
		return doh.ErrChanged
	}
	outlets, release, err := c.lockDoHProxy(ctx, before.Config, cmd.Config)
	if err != nil {
		return err
	}
	defer release()
	// 更换运行中的服务商前, 先通过独立的 HTTPS 请求验证候选. 旧服务在预检期间继续处理查询.
	if before.Enabled && cmd.Config.Enabled && !sameDoHResolvers(before.Config, cmd.Config) {
		results, err := doh.TestWithProxies(ctx, doh.TestRequest{Providers: cmd.Config.Providers}, outlets)
		if err != nil || !availableDoH(results) {
			return doh.ErrProbe
		}
	}
	if cmd.Config.Enabled {
		if err := c.inspectDoHDNS(snapshot.Image.DNS, false); err != nil {
			return err
		}
	}
	tx := newDoHTransaction(snapshot, before, cmd.Config, install)
	if err := c.saveDoHTransaction(&tx, ""); err != nil {
		if _, e := os.Lstat(c.dohPath(dohJournal)); e == nil {
			return doh.ErrRecovery
		}
		return err
	}
	if install {
		// 下载阶段释放共享的 DHCP 写锁. 安装结束后再次核对上游和受管文件.
		unlock()
		unlock = nil
		err = c.installDoH(ctx, snapshot.Missing)
		wait, cancel := context.WithTimeout(context.WithoutCancel(ctx), 12*time.Second)
		defer cancel()
		var lockErr error
		unlock, lockErr = c.lockDeviceDHCP(wait)
		if lockErr != nil {
			return doh.ErrRecovery
		}
		if err == nil {
			latest, e := c.readDoH(ctx)
			switch {
			case e != nil:
				err = e
			case !reflect.DeepEqual(latest.Image, tx.Before):
				err = doh.ErrChanged
			default:
				err = c.advanceDoH(&tx, false)
			}
		}
	}
	if err == nil {
		err = c.activateDoH(ctx, tx.Before, tx.After, false)
	}
	if err == nil {
		if err = c.advanceDoH(&tx, true); err == nil {
			if err = c.clearDoHTransaction(tx); err == nil {
				return nil
			}
		}
		return doh.ErrRecovery
	}
	// 浏览器断开或安装超时后使用独立时限, 回滚失败则保留记录交给共用恢复任务.
	rollback, cancel := context.WithTimeout(context.WithoutCancel(ctx), 35*time.Second)
	defer cancel()
	if recovery := c.recoverDoH(rollback); recovery != nil {
		return errors.Join(doh.ErrRecovery, recovery)
	}
	return err
}

func newDoHTransaction(s dohSnapshot, before dohSettings, config doh.Config, install bool) dohTransaction {
	next := dohSettings{Config: config, Generation: Revision(config), Assets: map[string]string{}}
	after := dohImage{Files: dohAssets(), DNS: s.Image.DNS, Boot: config.Enabled, Running: config.Enabled}
	if before.Enabled {
		after.DNS = before.Original
	}
	if config.Enabled {
		next.Original = after.DNS
		after.DNS = next.Original.encrypted(config.Strategy)
	}
	for path, content := range after.Files {
		next.Assets[path] = Revision(content)
	}
	body, _ := json.Marshal(next)
	after.Files[dohFile] = string(body)
	return dohTransaction{Before: s.Image, After: after, Preparing: install, Fresh: install && slices.Contains(s.Missing, "https-dns-proxy")}
}

func (c *Client) saveDoHTransaction(tx *dohTransaction, old string) error {
	data, err := json.Marshal(tx)
	if err != nil {
		return doh.ErrConfig
	}
	if old == "" {
		if err := c.dohDirectory(dohDir); err != nil {
			return err
		}
		if err := installManagedFile(c.dohPath(dohJournal), string(data)); err != nil {
			return doh.ErrConfig
		}
		return nil
	}
	return c.dohPublish(dohJournal, old, string(data))
}

func (c *Client) advanceDoH(tx *dohTransaction, committed bool) error {
	old, _ := json.Marshal(tx)
	tx.Preparing = false
	tx.Committed = committed
	return c.saveDoHTransaction(tx, string(old))
}

func (c *Client) clearDoHTransaction(tx dohTransaction) error {
	data, _ := json.Marshal(tx)
	return c.dohPublish(dohJournal, string(data), "")
}

func (c *Client) recoverDoH(ctx context.Context) error {
	body, err := c.dohRead(dohJournal)
	if err != nil || body == "" {
		return err
	}
	var tx dohTransaction
	if json.Unmarshal([]byte(body), &tx) != nil || !tx.valid() {
		return doh.ErrConflict
	}
	switch {
	case tx.Preparing:
		if err := c.finishStockDoH(ctx, tx.Fresh); err != nil {
			return err
		}
	case !tx.Committed:
		if err := c.activateDoH(ctx, tx.After, tx.Before, true); err != nil {
			return err
		}
	}
	return c.clearDoHTransaction(tx)
}

func (tx dohTransaction) valid() bool {
	if tx.Preparing && tx.Committed || tx.After.Files[dohFile] == "" {
		return false
	}
	for _, image := range []dohImage{tx.Before, tx.After} {
		s, err := image.settings()
		_, hasConfig := image.Files[dohFile]
		if !hasConfig || err != nil || len(image.Files) != len(dohAssets())+1 {
			return false
		}
		for name := range dohAssets() {
			body, ok := image.Files[name]
			if !ok || body != "" && body != dohAssets()[name] && s.Assets[name] != Revision(body) {
				return false
			}
		}
		if s.Enabled {
			if !reflect.DeepEqual(image.DNS, s.Original.encrypted(s.Strategy)) && !reflect.DeepEqual(image.DNS, s.Original) {
				return false
			}
		} else if !image.DNS.supported() {
			return false
		}
	}
	return true
}
