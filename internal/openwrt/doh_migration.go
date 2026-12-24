package openwrt

import (
	"context"
	"encoding/json"
	"maps"
	"strings"

	"capybara/internal/doh"
	"capybara/internal/layout"
)

// 旧事务的路径也是恢复快照的一部分. 仅映射已知的两项, 保留脚本与配置原文,
// 让原事务先完成回滚或清理, 再迁移其最终留下的配置.
func parseDoHTransaction(body string) (dohTransaction, error) {
	var tx dohTransaction
	if json.Unmarshal([]byte(body), &tx) != nil {
		return tx, doh.ErrConflict
	}
	for _, image := range []dohImage{tx.Before, tx.After} {
		for _, name := range []string{dohFile, dohMonitor} {
			legacy := layout.LegacyDoH + strings.TrimPrefix(name, dohDir)
			if value, ok := image.Files[legacy]; ok {
				if _, duplicate := image.Files[name]; duplicate {
					return tx, doh.ErrConflict
				}
				delete(image.Files, legacy)
				image.Files[name] = value
			}
		}
	}
	if !tx.valid() {
		return tx, doh.ErrConflict
	}
	if tx.Relocating {
		expected, err := relocatedDoHFiles(tx.Before)
		if err != nil || tx.Preparing || tx.Committed || tx.Fresh || !maps.Equal(tx.After.Files, expected) {
			return tx, doh.ErrConflict
		}
	}
	return tx, nil
}

// 保留旧版本的服务逻辑和探测方式, 只迁移路径及对应摘要.
// 原有监控进程可持续使用旧目录链接, 下次启动直接读新路径.
func relocatedDoHFiles(before dohImage) (map[string]string, error) {
	s, err := before.settings()
	if err != nil || s.Assets[legacyDoHMonitor] == "" || s.Assets[dohMonitor] != "" {
		return nil, doh.ErrConflict
	}
	files := maps.Clone(before.Files)
	files[dohKeep] = dohAssets()[dohKeep]
	for _, name := range []string{dohService, dohMonitor} {
		files[name] = strings.ReplaceAll(files[name], layout.LegacyDoH+"/", dohDir+"/")
	}
	s.Assets[dohMonitor] = s.Assets[legacyDoHMonitor]
	delete(s.Assets, legacyDoHMonitor)
	for name := range dohAssets() {
		if files[name] != "" {
			s.Assets[name] = Revision(files[name])
		}
	}
	config, err := json.Marshal(s)
	if err != nil {
		return nil, doh.ErrConfig
	}
	files[dohFile] = string(config)
	return files, nil
}

func (c *Client) migrateDoH(ctx context.Context) error {
	body, err := c.dohRead(dohFile)
	if err != nil || body == "" {
		return err
	}
	settings, err := parseDoH(body)
	if err != nil || settings.Assets[legacyDoHMonitor] == "" {
		return err
	}
	tx := dohTransaction{Relocating: true}
	tx.Before.Files = map[string]string{dohFile: body}
	for name := range dohAssets() {
		value, err := c.dohRead(name)
		if err != nil {
			return err
		}
		tx.Before.Files[name] = value
	}
	tx.After.Files, err = relocatedDoHFiles(tx.Before)
	if err != nil || !tx.valid() {
		return doh.ErrConflict
	}
	if err := c.saveDoHTransaction(&tx, ""); err != nil {
		return err
	}
	return c.recoverDoH(ctx)
}

// 只向前完成已登记的路径迁移. 配置最后发布, 整个过程沿用现有上游和开机状态.
func (c *Client) moveDoHAssets(tx dohTransaction) error {
	for name, next := range tx.After.Files {
		current, err := c.dohRead(name)
		if err != nil {
			return err
		}
		if current != tx.Before.Files[name] && current != next {
			return doh.ErrConflict
		}
	}
	for _, name := range []string{dohKeep, dohMonitor, dohService, dohFile} {
		if err := c.dohPublish(name, tx.Before.Files[name], tx.After.Files[name]); err != nil {
			return err
		}
		if current, err := c.dohRead(name); err != nil {
			return err
		} else if current != tx.After.Files[name] {
			return doh.ErrConflict
		}
	}
	return nil
}
