package openwrt

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"time"

	"capybara/internal/doh"
)

type dohImage struct {
	Files   map[string]string
	DNS     dohUpstream
	Running bool
	Boot    bool
}

func (i dohImage) settings() (dohSettings, error) { return parseDoH(i.Files[dohFile]) }

type dohSnapshot struct {
	Image   dohImage
	Missing []string
	Drift   bool
}

// 服务商的健康变化、租约和 host 修改独立于设置版本. 外部上游修改和启动状态参与版本核对.
func (c *Client) readDoH(ctx context.Context) (dohSnapshot, error) {
	var snapshot dohSnapshot
	image := &snapshot.Image
	image.Files = make(map[string]string)
	body, err := c.dohRead(dohFile)
	if err != nil {
		return snapshot, err
	}
	image.Files[dohFile] = body
	settings, err := image.settings()
	if err != nil {
		return snapshot, err
	}
	image.DNS, err = c.dohDNS(ctx, struct{}{})
	if err != nil {
		return snapshot, err
	}
	if settings.Enabled {
		want := settings.Original.encrypted(settings.Strategy)
		if !reflect.DeepEqual(want, image.DNS) {
			// 管理员还原到已知原值时可显式修复, 第三种状态等待人工核对.
			if !reflect.DeepEqual(image.DNS, settings.Original) {
				return snapshot, doh.ErrConflict
			}
			snapshot.Drift = true
		}
	} else if !image.DNS.supported() {
		return snapshot, doh.ErrConflict
	}
	for path, content := range dohAssets() {
		value, err := c.dohRead(path)
		if err != nil {
			return snapshot, err
		}
		if value != "" && value != content && Revision(value) != settings.assetRevision(path) {
			return snapshot, doh.ErrConflict
		}
		image.Files[path] = value
		info, err := os.Stat(c.dohPath(path))
		if value != content && !settings.compatibleAsset(path, value) || err != nil || info.Mode() != dohMode(path) {
			snapshot.Drift = true
		}
	}
	links, err := c.dohLinks()
	if err != nil {
		return snapshot, err
	}
	if links == 1 {
		snapshot.Drift = true
	}
	if image.Files[dohService] != "" {
		image.Boot = c.dohRun(ctx, dohService, "enabled") == nil
		image.Running = c.dohRun(ctx, dohService, "running") == nil
	}
	if c.dohStockActive(ctx) {
		return snapshot, doh.ErrConflict
	}
	snapshot.Missing = c.dohMissing()
	if c.nlbwExecutable(dohBinary) != nil {
		if value, err := c.dohRead(stockConfig); err != nil || value != "" && value != neutralDoH {
			return snapshot, doh.ErrConflict
		}
	}
	return snapshot, nil
}

func (c *Client) dohStatus(ctx context.Context) (doh.Status, error) {
	snapshot, err := c.readDoH(ctx)
	settings, _ := snapshot.Image.settings()
	status := doh.Status{Revision: Revision(snapshot), Config: settings.Config}
	if !status.Config.Valid() {
		status.Config = doh.Default()
	}
	if _, e := os.Lstat(c.dohPath(dohJournal)); e == nil || errors.Is(err, doh.ErrPending) {
		status.State = "pending"
		return status, nil
	}
	switch {
	case errors.Is(err, doh.ErrConflict):
		status.State = "conflict"
	case err != nil:
		return doh.Status{}, err
	case len(snapshot.Missing) > 0:
		status.State = "missing"
	case !settings.Enabled:
		status.State = "disabled"
	case snapshot.Drift || !snapshot.Image.Boot:
		status.State = "mismatch"
	case !snapshot.Image.Running:
		status.State = "stopped"
	case c.inspectDoHDNS(snapshot.Image.DNS, true) != nil:
		status.State = "mismatch"
	default:
		health, err := c.readDoHHealth(settings)
		if err != nil {
			status.State = "stopped"
			break
		}
		status.State, status.Health = health.State, health
		if health.State == "running" {
			_, status.StatsUpdate = c.upstreamMetrics(ctx, settings, health.Results)
		}
	}
	return status, nil
}

func (c *Client) readDoHHealth(settings dohSettings) (*doh.Health, error) {
	var health doh.Health
	raw, err := c.dohRead(dohHealth)
	if err != nil || json.Unmarshal([]byte(raw), &health) != nil || len(health.Results) != len(settings.Providers) || health.Generation != settings.Generation ||
		health.CheckedAt < time.Now().Unix()-120 || health.CheckedAt > time.Now().Unix()+60 {
		return nil, doh.ErrStart
	}
	switch health.State {
	case "running", "fallback", "failed":
		return &health, nil
	}
	return nil, doh.ErrStart
}

func (c *Client) DoH(ctx context.Context) (doh.Status, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	return c.dohStatus(ctx)
}

// 变更名称和排序时沿用原有服务商. 同时核对服务地址, 代理出口及引导 DNS.
func sameDoHResolvers(a, b doh.Config) bool {
	if len(a.Providers) != len(b.Providers) {
		return false
	}
	for _, p := range a.Providers {
		found := false
		for _, q := range b.Providers {
			if p.URL == q.URL && p.Target == q.Target && reflect.DeepEqual(p.Bootstrap, q.Bootstrap) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func availableDoH(results []doh.Result) bool {
	for _, r := range results {
		if r.Reason == "" && r.LatencyMs > 0 {
			return true
		}
	}
	return false
}
