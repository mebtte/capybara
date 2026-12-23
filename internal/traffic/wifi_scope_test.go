package traffic

import (
	"maps"
	"path/filepath"
	"testing"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

func (s *testWiFiSource) enableMeter(id string) {
	sample := s.cfg.Traffic[id]
	sample.Internet = maps.Clone(sample.Bands)
	sample.LAN = maps.Clone(sample.Bands)
	s.cfg.Traffic[id] = sample
}

func (s *testWiFiSource) usage(t *testing.T, db *store.Store) WiFiUsage {
	t.Helper()
	u, err := WiFiReports(t.Context(), db, s.at, s.cfg)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func addClass(bands map[string]openwrt.WANObservation, radio string, upload, download uint64) {
	b := bands[radio]
	b.Traffic.Upload += upload
	b.Traffic.Download += download
	bands[radio] = b
}

func TestWiFiTrafficBreakdown(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "wifi.db")
	db := openArchive(t, path)
	s := wifiCounters()
	s.enableMeter("home")
	s.enableMeter("guest")
	s.save(t, db)
	home := s.cfg.Traffic["home"]
	s.at = s.at.Add(time.Minute)
	s.add("home", "low", 90, 220)
	addClass(home.Internet, "low", 2, 20)
	addClass(home.Internet, "high", 10, 100)
	addClass(home.LAN, "low", 4, 30)
	addClass(home.LAN, "high", 5, 50)
	addClass(s.cfg.Traffic["guest"].LAN, "low", 99, 33)
	check := func() {
		t.Helper()
		u := s.usage(t, db)
		if u.Traffic["home"].Totals[2] != (openwrt.Traffic{Upload: 21, Download: 200}) ||
			u.TrafficInternet["home"].Totals[2] != (openwrt.Traffic{Upload: 12, Download: 120}) ||
			u.TrafficLAN["home"].Totals[2] != (openwrt.Traffic{Upload: 9, Download: 80}) ||
			u.Traffic["guest"].Totals[2] != (openwrt.Traffic{Upload: 99, Download: 33}) ||
			u.TrafficInternet["guest"].States[2] != ready || u.TrafficInternet["guest"].Totals[2] != (openwrt.Traffic{}) {
			t.Fatal(u)
		}
	}
	check()
	s.save(t, db)
	db = openArchive(t, path)
	check()
	// 单个频段暂时缺少分类时用接口总量. 计数恢复后从旧分类基准继续.
	up, lan := home.Internet["low"], home.LAN["low"]
	delete(home.Internet, "low")
	delete(home.LAN, "low")
	s.at = s.at.Add(time.Minute)
	s.save(t, db)
	u := s.usage(t, db)
	if u.Traffic["home"].Totals[0].Upload != 90 || u.Traffic["home"].States[0] != ready ||
		u.TrafficLAN["home"].States[0] != incomplete || u.TrafficInternet["home"].Totals[0].Upload != 12 {
		t.Fatal(u)
	}
	home.Internet["low"], home.LAN["low"] = up, lan
	s.at = s.at.Add(time.Minute)
	check()
	// 相同接口的 nft 表重建后即使读数更高, 也须从新计数起点计算.
	up.BootID, up.Traffic = "boot1:next", openwrt.Traffic{Upload: 200, Download: 500}
	home.Internet["low"] = up
	s.save(t, db)
	u = s.usage(t, db)
	if u.TrafficInternet["home"].Totals[0].Upload != 212 || u.TrafficInternet["home"].States[0] != incomplete ||
		u.Traffic["home"].Totals[0].Upload != 90 {
		t.Fatal(u)
	}
}

func TestWiFiTrafficBreakdownUpgrade(t *testing.T) {
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "wifi.db"))
	s := wifiCounters()
	s.save(t, db)
	s.at = s.at.Add(time.Minute)
	s.add("home", "low", 80, 100)
	s.save(t, db)
	if usage := s.usage(t, db); len(usage.TrafficInternet) != 0 || len(usage.TrafficLAN) != 0 {
		t.Fatal("unexpected category for historical data")
	}
	s.at = s.at.Add(time.Minute)
	start := s.at
	s.enableMeter("home")
	s.save(t, db)
	home := s.cfg.Traffic["home"]
	addClass(home.LAN, "high", 1, 7)
	addClass(home.Internet, "low", 2, 8)
	s.add("home", "low", 5, 16)
	s.at = time.Date(2027, 1, 1, 0, 0, 2, 0, s.at.Location())
	s.save(t, db)
	s.at = s.at.Add(time.Minute)
	addClass(home.Internet, "low", 3, 9)
	addClass(home.LAN, "high", 4, 10)
	u := s.usage(t, db)
	pub, local, all := u.TrafficInternet["home"], u.TrafficLAN["home"], u.Traffic["home"]
	if len(u.TrafficInternet) != 1 || pub.ResetAt == nil || !pub.ResetAt.Equal(start) ||
		pub.Totals[2].Upload != 5 || local.Totals[2].Upload != 5 ||
		all.Daily[1].Upload != 85 || all.Daily[0].Upload != 7 || all.Totals[2].Upload != 92 {
		t.Fatal(u)
	}
	for range 91 {
		s.at = s.at.AddDate(0, 0, 1).Add(-time.Duration(s.at.Minute()) * time.Minute)
		addClass(home.Internet, "high", 10, 20)
		addClass(home.LAN, "low", 5, 5)
		s.save(t, db)
	}
	u = s.usage(t, db)
	for _, report := range []Report{u.Traffic["home"], u.TrafficInternet["home"], u.TrafficLAN["home"]} {
		if len(report.Daily) != 90 || report.ResetAt != nil || report.States[4] != ready {
			t.Fatal(report)
		}
	}
	if u.Traffic["home"].Totals[4].Upload != 89*15 || u.TrafficInternet["home"].Totals[2].Download != 6*20 ||
		u.TrafficLAN["home"].Totals[2].Download != 6*5 {
		t.Fatal(u)
	}
}

func TestWiFiTrafficMeterAfterActivation(t *testing.T) {
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "wifi.db"))
	s := wifiCounters()
	readings := maps.Clone(s.cfg.Traffic["home"].Bands)
	clear(s.cfg.Traffic["home"].Bands)
	if err := CaptureWiFiChange(t.Context(), db, s.at, s.cfg); err != nil {
		t.Fatal(err)
	}
	s.at = s.at.Add(time.Minute)
	maps.Copy(s.cfg.Traffic["home"].Bands, readings)
	s.enableMeter("home")
	for range 2 {
		u := s.usage(t, db)
		if u.TrafficInternet["home"].Totals[0].Upload != 200 || u.TrafficLAN["home"].Totals[0].Download != 400 ||
			u.Traffic["home"].Totals[0] != (openwrt.Traffic{Upload: 400, Download: 800}) {
			t.Fatal(u)
		}
		s.save(t, db)
	}
}

func TestWiFiTrafficDisableDuringMeterGap(t *testing.T) {
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "wifi.db"))
	s := wifiCounters()
	s.enableMeter("home")
	s.save(t, db)
	s.at = s.at.Add(time.Minute)
	s.add("home", "low", 19, 31)
	clear(s.cfg.Traffic["home"].Internet)
	clear(s.cfg.Traffic["home"].LAN)
	s.save(t, db)
	s.cfg.Networks[0].Disabled = true
	if err := CaptureWiFiChange(t.Context(), db, s.at, s.cfg); err != nil {
		t.Fatal(err)
	}
	u := s.usage(t, db)
	if u.Traffic["home"].States[0] != ready || u.Traffic["home"].Totals[0].Upload != 19 ||
		u.TrafficInternet["home"].States[0] != incomplete || u.TrafficLAN["home"].States[0] != incomplete {
		t.Fatal(u)
	}
}
