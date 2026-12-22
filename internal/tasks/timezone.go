package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"
	"time"
	_ "time/tzdata" // 精简固件可能只安装 /etc/TZ, 预览仍需要未来的夏令时规则.
)

// 读取已提交的 UCI 地区名, 用路由器 libc 计算同一时刻 crond 实际使用的 UTC 偏移.
const routerClockCode = `
let uci = require("uci").cursor();
if (!uci.load("/etc/config/system")) exit(1);
let section = uci.get_first("system", "system");
if (!section) exit(1);
let zone = uci.get("system", section, "zonename") || "";
let now = time(), wall = timegm(localtime(now));
if (type(zone) != "string" || length(zone) > 128 || wall == null) exit(1);
printf("%J", {zone, now, offset: wall-now});
`

func RouterTime(ctx context.Context) (time.Time, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	data, err := exec.CommandContext(ctx, "/usr/bin/ucode", "-e", routerClockCode).Output()
	if err != nil {
		return time.Time{}, "", err
	}
	var clock struct {
		Zone   string
		Now    int64
		Offset int
	}
	if err := json.Unmarshal(data, &clock); err != nil {
		return time.Time{}, "", err
	}
	return routerZone(clock.Zone, clock.Now, clock.Offset)
}

func routerZone(zone string, unix int64, offset int) (time.Time, string, error) {
	now := time.Unix(unix, 0)
	zone = strings.ReplaceAll(zone, " ", "_")
	if zone != "" && zone != "Local" {
		if loc, err := time.LoadLocation(zone); err == nil {
			local := now.In(loc)
			if _, actual := local.Zone(); actual == offset {
				return local, zone, nil
			}
		}
	}
	// 旧配置可能只有 POSIX 规则, 或管理员单独修改过 /etc/TZ.
	// 此时按实际 UTC 偏移预览, 返回浏览器可直接使用的固定时区标识.
	if offset == 0 {
		return now.UTC(), "UTC", nil
	}
	if offset <= -24*3600 || offset >= 24*3600 || offset%60 != 0 {
		return time.Time{}, "", errors.New("路由器时区偏移异常")
	}
	local := now.In(time.FixedZone("", offset))
	return local, local.Format("-07:00"), nil
}
