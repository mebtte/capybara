package proxy

import (
	"context"
	"errors"

	"capybara/internal/openwrt"
)

// 内置版本可离线安装, 也用于读取早期仅记录版本号的配置和恢复日志.
const (
	recommended         = "v1.19.35"
	UploadSize    int64 = 20698645
	maxKernelSize       = 128 << 20
)

type release struct {
	Size   int64  `json:"size"`
	Digest string `json:"digest"`
}

type kernelPackage struct {
	Archive release `json:"archive"`
	Binary  release `json:"binary"`
}

var officialPackage = kernelPackage{
	Archive: release{UploadSize, "c905e5b269be631c0b0335ea23e26693d168f01ffc6bedcd818f6e7fa86fcf94"},
	Binary:  release{57344126, "482a2c247334e892356598d956d492067d100cc7cc874145b0e0c96e4529db13"},
}

// 当前内核和回退内核均随配置保存校验信息. 服务重启和断电恢复时直接核对本地文件.
func loadKernel(version string, pkg **kernelPackage) bool {
	if version == "" {
		return *pkg == nil
	}
	if version == recommended {
		if *pkg == nil {
			builtin := officialPackage
			*pkg = &builtin
		}
		return **pkg == officialPackage
	}
	p := *pkg
	return validKernelVersion(version) && p != nil &&
		p.Archive.Size > 0 && p.Archive.Size <= maxArchiveSize && keyPattern.MatchString(p.Archive.Digest) &&
		p.Binary.Size > 0 && p.Binary.Size <= maxKernelSize && keyPattern.MatchString(p.Binary.Digest)
}

// 首次安装使用内置包. 更新只选择更高的正式版, 同版本重装使用原先核对过的摘要.
func targetKernel(c Config, latest *kernelRelease) kernelRelease {
	target := kernelRelease{recommended, officialPackage.Archive}
	if c.Version != "" {
		if newerKernel(c.Version, target.version) {
			target = kernelRelease{c.Version, c.Kernel.Archive}
		}
		if latest != nil && newerKernel(latest.version, target.version) {
			target = *latest
		}
	}
	return target
}

func (k kernelRelease) revision(c Config) string {
	// 将目标版本和压缩包绑定到确认时的服务状态, 订阅和设备变更独立核对.
	return openwrt.Revision([]any{c.serviceRevision(), k.version, k.archive})
}

func (k kernelRelease) check(c Config, q Command) error {
	switch q.Action {
	case "upload", "update":
		if q.Revision != k.revision(c) {
			return ErrChanged
		}
		if q.Action == "update" && (c.Version == "" || !newerKernel(k.version, c.Version)) {
			return ErrChanged
		}
		return nil
	case "install":
		if c.Version != "" && c.Version != k.version {
			return ErrChanged
		}
	case "check-update":
		if c.Version == "" {
			return ErrOffline
		}
	}
	return c.check(q)
}

func (m *Manager) UploadSize(revision string) (int64, error) {
	c, _, err := m.load()
	if err != nil {
		return 0, err
	}
	k := targetKernel(c, m.latest.Load())
	if revision != k.revision(c) {
		return 0, ErrChanged
	}
	return k.archive.Size, nil
}

func (m *Manager) checkUpdate(ctx context.Context, c Config) error {
	// 每次主动检查都以本次返回的发布信息为准.
	m.latest.Store(nil)
	latest, err := latestKernel(ctx, m.client)
	if err != nil {
		return err
	}
	// 同一标签的已验证产物必须保持一致, 防止缓存或回退文件被悄悄替换.
	if latest.version == recommended && latest.archive != officialPackage.Archive ||
		latest.version == c.Version && latest.archive != c.Kernel.Archive ||
		latest.version == c.Previous && latest.archive != c.PreviousKernel.Archive {
		return errors.New("Mihomo 发布包与已验证的版本不一致, 请核对官方发布信息")
	}
	m.latest.Store(&latest)
	return nil
}

func (k kernelRelease) selectPackage(c *Config) {
	updating := c.Version != "" && c.Version != k.version
	if c.Version != k.version {
		pkg := kernelPackage{Archive: k.archive}
		if k.version == recommended {
			pkg = officialPackage
		} else if k.version == c.Previous {
			pkg = *c.PreviousKernel
		}
		c.Previous, c.PreviousKernel = c.Version, c.Kernel
		c.Version, c.Kernel = k.version, &pkg
	}
	if !updating {
		c.Enabled = true
	}
}
