package dnsconfig

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"path/filepath"
	"strings"

	"capybara/internal/dnsstats/model"
	"capybara/internal/openwrt"
)

// 版本与选择写进同一私有文件. 服务只接受完整的开启令牌, 每次重开使用新的统计周期.
func (m *Manager) Enhanced(ctx context.Context, expected string, enabled bool) (string, bool, error) {
	unlock, err := m.configLock(ctx)
	if err != nil {
		return "", false, err
	}
	defer unlock()
	if expected != "" {
		if err := m.recoverLocked(ctx); err != nil {
			return "", false, err
		}
	}
	file := filepath.Base(model.EnhancedPath)
	body, err := m.raw(file)
	if err != nil {
		return "", false, err
	}
	revision, off := strings.CutPrefix(string(body), "-")
	active := body != nil && !off
	if body == nil {
		revision = openwrt.Revision("dns-statistics-off")
	} else if !openwrt.ValidRevision(revision) {
		return "", false, ErrConflict
	}
	if expected == "" {
		return revision, active, nil
	}
	if expected != revision {
		return revision, active, ErrChanged
	}
	if active == enabled {
		return revision, active, nil
	}
	var token [16]byte
	rand.Read(token[:])
	revision = hex.EncodeToString(token[:])
	data := revision
	if !enabled {
		data = "-" + data
	}
	if err := m.write(file, []byte(data)); err != nil {
		return "", false, err
	}
	read, err := m.raw(file)
	if err != nil || string(read) != data {
		return "", false, ErrStorage
	}
	return revision, enabled, nil
}
