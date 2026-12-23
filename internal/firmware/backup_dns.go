package firmware

import (
	"capybara/internal/dnsconfig"
	"capybara/internal/layout"
	"os"
	"path/filepath"
	"strings"
)

const dnsDir = dnsconfig.Root
const dnsConfig = dnsDir + "/config.json"

// 只有精确映射和停用的订阅时也保留备注和订阅定义. 服务程序由原生 keep.d 清单携带.
func (files historyFiles) includeDNS(root string) error {
	dir := filepath.Join(root, dnsDir)
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil || !layout.TrustedDir(filepath.Dir(dir)) || !privateDir(dir) {
		return os.ErrPermission
	}
	for _, e := range entries {
		name := e.Name()
		if name == "enhanced" || name == "config.json" || name == "rules" || strings.HasPrefix(name, "feed-") && len(name) == 69 {
			if err := files.includePrivate(root, filepath.Join(dnsDir, name)); err != nil {
				return err
			}
		}
	}
	return nil
}
func dnsData(name string) bool {
	f, ok := strings.CutPrefix(name, dnsDir+"/")
	if !ok {
		return false
	}
	return f == "enhanced" || f == "config.json" || f == "rules" || strings.HasPrefix(f, "feed-") || strings.HasPrefix(f, ".publish-") || f == "config.lock" || f == "download.lock"
}
