package tasks

import (
	"os"
	"testing"
	"time"
)

func TestRouterTaskZone(t *testing.T) {
	for _, tc := range []struct {
		zone   string
		offset int
		want   string
	}{
		{"America/New York", -5 * 3600, "America/New_York"},
		{"Asia/Shanghai", 8 * 3600, "Asia/Shanghai"},
		{"Asia/Shanghai", 0, "UTC"},
		{"", 345 * 60, "+05:45"},
		{"invalid", -210 * 60, "-03:30"},
	} {
		unix := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC).Unix()
		local, name, err := routerZone(tc.zone, unix, tc.offset)
		if _, offset := local.Zone(); err != nil || name != tc.want || offset != tc.offset || local.Unix() != unix {
			t.Error(tc, name, local, err)
		}
	}
	if _, _, err := routerZone("", 123, 86400); err == nil {
		t.Error("accepted invalid offset")
	}
}

func TestTaskRouterClock(t *testing.T) {
	if _, err := os.Stat("/etc/openwrt_release"); err != nil {
		t.Skip("requires OpenWrt")
	}
	local, zone, err := RouterTime(t.Context())
	if err != nil || zone == "" || time.Since(local).Abs() > 4*time.Second {
		t.Fatal(local, zone, err)
	}
	t.Log(local, zone)
}
