package openwrt

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"
)

type wifiProvision struct {
	Existing *wifiResult
	Name     string
	Undo     func(context.Context) error
	Journal  *wifiJournal
}

type wifiZone struct {
	Gateway  string    `json:"gateway"`
	Ports    string    `json:"ports,omitempty"`
	Internet bool      `json:"internet"`
	LAN      bool      `json:"lan"`
	Admin    bool      `json:"admin"`
	Limit    WiFiLimit `json:"limit,omitzero"`
}

type zoneChange struct {
	Validate bool      `json:"validate,omitempty"`
	Wireless string    `json:"wireless,omitempty"`
	Name     string    `json:"name"`
	Before   *wifiZone `json:"before"`
	After    *wifiZone `json:"after"`
	Probe    bool      `json:"probe,omitempty"`
	Create   bool      `json:"create,omitempty"`
	Undo     bool      `json:"undo,omitempty"`
}

type zoneResult struct {
	State     string        `json:"state"`
	Existing  *wifiZone     `json:"existing"`
	Addresses []wifiAddress `json:"addresses"`
}

func (c *Client) zoneScript(ctx context.Context, change zoneChange) (zoneResult, error) {
	var result zoneResult
	if !wifiManagedName.MatchString(change.Name) {
		return result, ErrWiFiConflict
	}
	if err := c.runUCIScript(ctx, localWiFiCode, change, &result); err != nil {
		return result, err
	}
	switch {
	case result.State == "shared":
		return result, ErrWiFiSharedLAN
	case result.State == "conflict":
		return result, ErrWiFiConflict
	case change.Probe && result.State == "ready", !change.Probe && result.State == "applied":
		return result, nil
	default:
		return result, errResponse
	}
}

func (c *Client) prepareWiFiNetwork(ctx context.Context, current string, internet bool, lan, admin *bool, limit *WiFiLimit, expected *WiFiAccessSnapshot) (wifiProvision, error) {
	name := current
	if name == "" {
		var id [4]byte
		rand.Read(id[:])
		name = "cbw" + hex.EncodeToString(id[:])
	}
	snapshot, err := c.zoneScript(ctx, zoneChange{Name: name, Probe: true, Create: current == ""})
	if err != nil {
		return wifiProvision{}, err
	}
	if (snapshot.Existing == nil) != (current == "") {
		return wifiProvision{}, ErrWiFiConflict
	}
	// 在 WiFi 写锁内核对弹窗旧值. 后续 UCI 提交还会核对本次读到的原配置, 保护并发外部编辑.
	if expected != nil {
		currentZone := snapshot.Existing
		if currentZone == nil {
			if expected.Gateway != "" {
				return wifiProvision{}, ErrWiFiConflict
			}
		} else if expected.Gateway != currentZone.Gateway || expected.Internet != currentZone.Internet ||
			expected.LAN != currentZone.LAN || expected.Admin != currentZone.Admin {
			return wifiProvision{}, ErrWiFiConflict
		}
	}
	next := wifiZone{Internet: internet, Ports: c.managementPorts}
	if snapshot.Existing == nil {
		next.Gateway, err = c.wifiGateway(ctx, snapshot.Addresses)
		if err != nil {
			return wifiProvision{}, err
		}
	} else {
		next.Gateway, next.LAN, next.Admin = snapshot.Existing.Gateway, snapshot.Existing.LAN, snapshot.Existing.Admin
		next.Limit = snapshot.Existing.Limit
	}
	if lan != nil {
		next.LAN = *lan
	}
	if admin != nil {
		next.Admin = *admin
	}
	if limit != nil {
		next.Limit = *limit
	}
	change := zoneChange{Name: name, Before: snapshot.Existing, After: &next}
	if snapshot.Existing != nil {
		return c.applyWiFiZone(ctx, change)
	}
	// 新建独立网段和旧热点迁移都先写恢复记录, 再提交第一个 UCI 包.
	j := wifiJournal{Action: "add", Name: name, Zone: next}
	if err := c.beginWiFiJournal(ctx, j); err != nil {
		return wifiProvision{}, err
	}
	setup, err := c.applyWiFiZone(ctx, change)
	if err != nil {
		if !errors.Is(err, ErrWiFiRollback) {
			c.finishWiFiJournal(ctx, &j)
		}
		return wifiProvision{}, err
	}
	setup.Journal = &j
	return setup, nil
}

func (c *Client) removeWiFiNetwork(ctx context.Context, name string, expected wifiZone) error {
	snapshot, err := c.zoneScript(ctx, zoneChange{Name: name, Probe: true})
	if err != nil {
		return err
	}
	if snapshot.Existing == nil || *snapshot.Existing != expected {
		return ErrWiFiConflict
	}
	_, err = c.applyWiFiZone(ctx, zoneChange{Name: name, Before: snapshot.Existing})
	return err
}

// 与自定义 host 共用 DHCP 写锁. UCI 逐段校验原值, 回滚时只接管本次变更.
func (c *Client) commitZone(ctx context.Context, change zoneChange) error {
	unlock, err := c.lockDeviceDHCP(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	if _, err := c.zoneScript(ctx, change); err != nil {
		return err
	}
	// 独立网段的编辑只修改 firewall. 同步完成后才能继续无线提交或清理恢复记录.
	if change.Before == nil || change.After == nil {
		if err := c.syncWiFiConfig("network", "dhcp", "firewall"); err != nil {
			return errUnavailable
		}
	} else if change.Wireless != "" && c.syncWiFiConfig("firewall") != nil {
		return errUnavailable
	}
	if err := c.reloadZone(ctx, change.Before == nil || change.After == nil); err != nil {
		return err
	}
	if c.accessReady {
		if err := c.checkManagement(ctx, change.Name, change.After != nil && change.After.Admin); err != nil {
			return err
		}
	}
	if err := c.checkWiFiLimit(ctx, change.Name, change.Before, change.After); err != nil {
		return err
	}
	if change.After != nil {
		return c.checkZone(ctx, change.Name, *change.After)
	}
	return nil
}

func (c *Client) applyWiFiZone(ctx context.Context, change zoneChange) (wifiProvision, error) {
	if err := ctx.Err(); err != nil {
		return wifiProvision{}, err
	}
	restore := func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		start := time.Now()
		err := c.commitZone(ctx, zoneChange{Name: change.Name, Before: change.After, After: change.Before, Undo: true})
		logStep(ctx, "wifi.network_rollback", start, err)
		return err
	}
	// 重载会中断当前管理连接, 提交后继续核对运行中的防火墙.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	if err := c.commitZone(ctx, change); err != nil {
		if !errors.Is(err, ErrWiFiConflict) && !errors.Is(err, ErrWiFiSharedLAN) && restore(ctx) != nil {
			return wifiProvision{}, ErrWiFiRollback
		}
		return wifiProvision{}, err
	}
	return wifiProvision{Name: change.Name, Undo: restore}, nil
}
