package firmware

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"capybara/internal/layout"
	"capybara/internal/proxy"
)

const (
	proxyDir    = proxy.Root
	proxyConfig = proxyDir + "/config.json"
)

var (
	webDAVFiles = []string{
		"webdav.json", "webdav-rules.json", "webdav-hosts.json", "webdav-dns-subscriptions.json",
		"webdav-proxy-outlets.json", "webdav-tasks.json", "webdav-task-deletions.json",
	}
	syncJournals = []string{dnsDir + "/transaction.json", "/etc/crontabs/.capybara-sync-rules.pending", "/etc/crontabs/.capybara-sync-rules.cleanup", proxyDir + "/transaction.json"}
)

// 原生备份中可能同时有目录入口和实际位置, 一律由当前磁盘快照提供凭据和同步基线.
func webDAVData(base string) bool {
	return !strings.Contains(base, "/") && (slices.Contains(webDAVFiles, base) || strings.HasPrefix(base, ".webdav-") ||
		(strings.HasPrefix(base, "webdav") && strings.HasSuffix(base, ".json.lock")))
}

func checkSyncPending(root string) error {
	for _, dir := range serviceDirs {
		if err := layout.CheckService(root, dir); err != nil {
			return err
		}
	}
	for _, name := range syncJournals {
		if _, err := os.Lstat(filepath.Join(root, name)); !os.IsNotExist(err) {
			return os.ErrInvalid
		}
	}
	return nil
}

func (files historyFiles) includeSync(root, base string) error {
	if err := checkSyncPending(root); err != nil {
		return err
	}
	if err := files.includeDNS(root); err != nil {
		return err
	}
	for _, file := range webDAVFiles {
		if err := files.includePrivate(root, filepath.Join(base, file)); err != nil {
			return err
		}
	}
	// 未安装内核时也可编辑分流规则. 配置和同步基线一起保留, 以便恢复后判别删除.
	dir := filepath.Join(root, proxyDir)
	if info, err := os.Lstat(dir); os.IsNotExist(err) {
		return nil
	} else if err != nil || !info.IsDir() || !layout.TrustedDir(filepath.Dir(dir)) {
		return os.ErrPermission
	}
	if err := files.includePrivate(root, proxyConfig); err != nil {
		return err
	}
	if files[proxyConfig] != nil && !privateDir(dir) {
		return os.ErrPermission
	}
	return nil
}

// 写入归档时由 backupFile 复核文件属主, 类型, 权限和链接数.
func (files historyFiles) includePrivate(root, name string) error {
	info, err := os.Lstat(filepath.Join(root, name))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode() != 0600 {
		return os.ErrPermission
	}
	files[name] = info
	return nil
}
