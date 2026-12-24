package openwrt

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"capybara/internal/atomicfile"
	"capybara/internal/doh"
	service "capybara/internal/doh/runtime"
	"capybara/internal/layout"
)

// 原始上游与服务配置共同备份, 停用时恢复. 临时事务记录只负责未完成的变更.
type dohSettings struct {
	doh.Config
	Generation string            `json:"generation"`
	Original   dohUpstream       `json:"original"`
	Assets     map[string]string `json:"assets"`
}

func (s dohSettings) valid() bool {
	return s.Generation == Revision(s.Config) && s.Config.Valid() && (!s.Enabled || s.Original.supported())
}

const dohMonitor = dohDir + "/monitor.uc"
const legacyDoHMonitor = layout.LegacyDoH + "/monitor.uc"

var dohMonitorRevision = Revision(service.Assets[dohMonitor])

func (s dohSettings) assetRevision(name string) string {
	if name == dohMonitor && s.Assets[name] == "" {
		return s.Assets[legacyDoHMonitor]
	}
	return s.Assets[name]
}

// 旧版代理探测与普通查询共用源地址, 可继续使用 dnsmasq 原生计数.
// 下次保存时在同一事务内更新脚本和上游.
func (s dohSettings) compatibleAsset(path, body string) bool {
	if body == "" {
		return false
	}
	// 兼容按原有路径登记的脚本摘要. 目录迁移只更换路径, 保留原探测逻辑.
	body = strings.ReplaceAll(body, dohDir+"/", layout.LegacyDoH+"/")
	if path == dohMonitor {
		switch Revision(body) {
		case "bb57d7992eff842190e0d5be32fc473a", "0877603dafe06e9b9b74d10fc0ef003e":
			return true
		}
	}
	if len(dohTargets(s.Providers)) != 0 {
		return false
	}
	switch path {
	case dohService:
		return Revision(body) == "8b2040776ce10c6b9e6f9fa760c0d206"
	case dohDir + "/monitor.uc":
		return Revision(body) == "cf13acfc3d3c3f3a03144a891be36965"
	}
	return false
}

// 升级清单同时保留 procd 启动入口和脚本. 软件包由系统软件源恢复.
var DoHAssetPaths = func() []string {
	paths := []string{dohFile, dohKeep, dohJournal, dohStartLink, dohStopLink, layout.AssetTarget(dohService)}
	for name := range service.Assets {
		paths = append(paths, name)
	}
	slices.Sort(paths)
	return paths
}()

func dohAssets() map[string]string {
	out := map[string]string{dohKeep: strings.Join(DoHAssetPaths, "\n") + "\n" + layout.LegacyDoH + "\n"}
	for name, body := range service.Assets {
		out[name] = body
	}
	return out
}

func dohMode(path string) os.FileMode {
	switch path {
	case dohFile, dohJournal:
		return 0600
	case dohKeep:
		return 0644
	default:
		return 0755
	}
}

func (c *Client) dohRead(name string) (string, error) {
	mode := inspectAsset
	if name == dohJournal || name == dohFile {
		mode = inspectPrivateRecord
	}
	path, err := c.dohStoragePath(name)
	if err != nil {
		return "", err
	}
	data, err := readManagedFile(path, mode, 256<<10, func(data []byte) bool { return len(data) > 0 })
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", dohLayoutError(err)
	}
	return string(data), nil
}

func dohDirectory(dir string) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return doh.ErrConfig
	}
	if !layout.TrustedDir(dir) {
		return doh.ErrConflict
	}
	return nil
}

// 同目录原子替换. 步骤可能在发布后中断, 因而恢复时同时允许前一份和目标内容.
func (c *Client) dohPublish(name, old, next string) error {
	path, err := c.dohStoragePath(name)
	if err != nil {
		return err
	}
	if err := c.dohPublishFile(name, path, old, next); err != nil {
		return err
	}
	// 实体先落盘, 再发布 procd 入口. 中断时可按已写入的实体补齐链接.
	if name == dohService && next != "" {
		if err := layout.LinkAsset(c.dohRoot, name); err != nil {
			return dohLayoutError(err)
		}
	}
	return nil
}

func (c *Client) dohPublishFile(name, path, old, next string) error {
	dir := filepath.Dir(path)
	if err := dohDirectory(dir); err != nil {
		return err
	}
	actual, err := c.dohRead(name)
	if err != nil {
		return err
	}
	if actual != old && actual != next {
		return doh.ErrConflict
	}
	if actual == next {
		if actual == "" {
			return nil
		}
		info, err := os.Lstat(path)
		if err == nil && info.Mode() == dohMode(name) {
			return nil
		}
	}
	if next == "" {
		if name == dohService {
			if err := layout.UnlinkAsset(c.dohRoot, name); err != nil {
				return dohLayoutError(err)
			}
		}
		if err := os.Remove(path); err != nil {
			return doh.ErrConfig
		}
	} else {
		f, err := os.CreateTemp(dir, ".doh-*")
		if err != nil {
			return doh.ErrConfig
		}
		defer os.Remove(f.Name())
		if _, err = f.WriteString(next); err == nil {
			err = f.Chmod(dohMode(name))
		}
		if err == nil {
			err = f.Sync()
		}
		if closeErr := f.Close(); err != nil || closeErr != nil {
			return doh.ErrConfig
		}
		if body, err := c.dohRead(name); err != nil {
			return err
		} else if body != actual {
			return doh.ErrConflict
		}
		if actual == "" {
			err = atomicfile.RenameNew(f.Name(), path)
		} else {
			err = os.Rename(f.Name(), path)
		}
		if err != nil {
			return doh.ErrConfig
		}
	}
	if syncConfigDir(dir) != nil {
		return doh.ErrConfig
	}
	return nil
}

func parseDoH(body string) (dohSettings, error) {
	if body == "" {
		return dohSettings{Config: doh.Default()}, nil
	}
	var s dohSettings
	d := json.NewDecoder(bytes.NewBufferString(body))
	d.DisallowUnknownFields()
	if !json.Valid([]byte(body)) || d.Decode(&s) != nil || !s.valid() {
		return dohSettings{}, doh.ErrConflict
	}
	return s, nil
}
