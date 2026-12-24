package openwrt

import (
	"context"
	"time"
)

// CheckManagementUpgrade 在试运行期间校验已安装版本和待升级版本.
// 保留旧版可识别的文件与运行规则, 直到程序切换完成.
func (c *Client) CheckManagementUpgrade(ctx context.Context) error {
	return c.checkManagementUpgrade(ctx, "")
}

func (c *Client) checkManagementUpgrade(ctx context.Context, root string) error {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	assets := accessChanges{root: root, files: accessFiles(c.managementPorts)}
	deny := accessDeny
	for _, name := range AccessAssetPaths {
		current, err := assets.read(name)
		if err != nil {
			return ErrManagementAccess
		}
		if current == assets.files[name] {
			continue
		}
		if name != accessHookPath {
			return ErrManagementAccess
		}
		deny = legacyAccessDeny([]byte(current))
		if deny == "" {
			return ErrManagementAccess
		}
	}
	req := accessRequest{Ports: c.managementPorts, Check: true}
	if c.runUCIScript(ctx, accessIncludeCode, req, nil) != nil {
		return ErrManagementAccess
	}
	if _, err := c.managementRules(ctx, deny); err != nil {
		return err
	}
	if _, err := c.localCommand(ctx, "/sbin/fw4", "check"); err != nil {
		return ErrManagementAccess
	}
	var checked bool
	if c.runUCIScript(ctx, accessPreflight, nil, &checked) != nil || !checked {
		return ErrManagementAccess
	}
	return nil
}
