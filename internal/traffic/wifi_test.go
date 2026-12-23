package traffic

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

type testWiFiSource struct {
	at  time.Time
	cfg openwrt.WiFiConfig
	err error
}

func (s *testWiFiSource) LocalTime(context.Context) (time.Time, error) { return s.at, nil }
func (s *testWiFiSource) WiFiTraffic(context.Context) (openwrt.WiFiConfig, error) {
	return s.cfg, s.err
}

func wifiCounters() *testWiFiSource {
	band := func(dev string, index int) openwrt.WANObservation {
		return openwrt.WANObservation{Device: dev, IfIndex: index, BootID: "boot1", Up: true,
			Traffic: openwrt.Traffic{Upload: 100, Download: 200}}
	}
	return &testWiFiSource{
		at: time.Date(2026, 12, 31, 21, 0, 0, 0, time.FixedZone("", 8*3600)),
		cfg: openwrt.WiFiConfig{
			Networks: []openwrt.WiFiNetwork{
				{ID: "home", SSID: "WiFi", Radio: "low", Secondary: "high"},
				{ID: "guest", SSID: "WiFi", Radio: "low"},
			},
			Traffic: map[string]openwrt.WiFiTrafficSample{
				"home": {Key: "group1", Bands: map[string]openwrt.WANObservation{
					"low": band("phy0-ap0", 3), "high": band("phy1-ap0", 4),
				}},
				"guest": {Key: "group2", Bands: map[string]openwrt.WANObservation{"low": band("phy0-ap1", 5)}},
			},
		},
	}
}

func (s *testWiFiSource) add(id, radio string, up, down uint64) {
	bands := s.cfg.Traffic[id].Bands
	b := bands[radio]
	b.Traffic.Upload += up
	b.Traffic.Download += down
	bands[radio] = b
}

func (s *testWiFiSource) save(t *testing.T, db *store.Store) {
	t.Helper()
	if err := SampleWiFi(t.Context(), s, db); err != nil {
		t.Fatal(err)
	}
}

func (s *testWiFiSource) reports(t *testing.T, db *store.Store) map[string]Report {
	t.Helper()
	reports, err := WiFiReports(t.Context(), db, s.at, s.cfg)
	if err != nil {
		t.Fatal(err)
	}
	return reports.Traffic
}

func TestWiFiTrafficByNetwork(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "wifi.db")
	db := openArchive(t, path)
	s := wifiCounters()
	if s.reports(t, db)["home"].States[2] != loading {
		t.Fatal("expected first sample to be pending")
	}
	s.save(t, db)
	start := s.at
	s.at = start.Add(time.Minute)
	s.add("home", "low", 20, 40)
	s.add("home", "high", 50, 10)
	s.add("guest", "low", 7, 3)
	r := s.reports(t, db)
	home := r["home"]
	if len(r) != 2 || home.ResetAt == nil || !home.ResetAt.Equal(start) || home.States[2] != ready ||
		home.Totals[2] != (openwrt.Traffic{Upload: 70, Download: 50}) ||
		r["guest"].Totals[2] != (openwrt.Traffic{Upload: 7, Download: 3}) {
		t.Fatal(r)
	}
	if h, err := db.WiFiHistory(t.Context()); err != nil || !h["group1"].Observed.Equal(start) {
		t.Fatal("list poll changed baseline", err)
	}
	// 重复采样和迟到的旧读数保持原值. 切换热点后, 已离开设备的历史留在原热点.
	s.save(t, db)
	s.save(t, db)
	wifiCounters().save(t, db)
	db = openArchive(t, path)
	if got := s.reports(t, db); !reflect.DeepEqual(got, r) {
		t.Fatal(got)
	}
	s.at = s.at.Add(time.Minute)
	s.add("guest", "low", 100, 200)
	s.cfg.Networks[0].SSID, s.cfg.Networks[0].ID = "Renamed", "new-id"
	s.cfg.Traffic["new-id"] = s.cfg.Traffic["home"]
	delete(s.cfg.Traffic, "home")
	got := s.reports(t, db)
	if got["new-id"].Totals != home.Totals || got["guest"].Totals[2].Upload != 107 {
		t.Fatal(got)
	}
}

func TestWiFiTrafficInterfaceChanges(t *testing.T) {
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "wifi.db"))
	s := wifiCounters()
	s.save(t, db)
	bands := s.cfg.Traffic["home"].Bands
	high := bands["high"]
	delete(bands, "high")
	s.at = s.at.Add(time.Minute)
	s.add("home", "low", 1, 2)
	s.save(t, db)
	if r := s.reports(t, db); r["home"].States[0] != incomplete || r["home"].Totals[0].Upload != 1 ||
		r["guest"].States[0] != ready || r["guest"].Totals[0] != (openwrt.Traffic{}) {
		t.Fatal(r)
	}
	s.at = s.at.Add(time.Minute)
	bands["high"] = high
	s.add("home", "high", 4, 8)
	s.save(t, db)
	if r := s.reports(t, db)["home"]; r.States[0] != ready || r.Totals[0] != (openwrt.Traffic{Upload: 5, Download: 10}) {
		t.Fatal(r)
	}
	// 低频增长足以掩盖高频重建. 分开计算才能保留两个频段各自的有效增量.
	s.at = s.at.Add(time.Minute)
	s.add("home", "low", 300, 500)
	high.Device, high.IfIndex, high.Traffic = "phy1-ap1", 7, openwrt.Traffic{Upload: 10, Download: 20}
	bands["high"] = high
	s.save(t, db)
	if r := s.reports(t, db)["home"]; r.States[0] != incomplete || r.Totals[0] != (openwrt.Traffic{Upload: 315, Download: 530}) {
		t.Fatal(r)
	}
	s.at = s.at.Add(time.Minute)
	for radio, b := range bands {
		b.BootID, b.Traffic = "boot2", openwrt.Traffic{Upload: 2, Download: 1}
		bands[radio] = b
	}
	s.save(t, db)
	s.cfg.Networks[0].Disabled = true
	s.at = s.at.Add(time.Minute)
	s.save(t, db)
	if r := s.reports(t, db)["home"]; r.Totals[0] != (openwrt.Traffic{Upload: 319, Download: 532}) {
		t.Fatal(r)
	}
	s.err = errors.New("radio unavailable")
	if err := SampleWiFi(t.Context(), s, db); !errors.Is(err, s.err) {
		t.Fatal(err)
	}
}

func TestWiFiTrafficActivation(t *testing.T) {
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "wifi.db"))
	s := wifiCounters()
	bands := s.cfg.Traffic["home"].Bands
	low, high := bands["low"], bands["high"]
	clear(bands)
	// 既有热点尚未取得第一份样本. 在配置保存前后的同一秒内启用双频热点.
	s.save(t, db)
	if s.reports(t, db)["home"].States[0] != loading {
		t.Fatal("unexpected baseline for unavailable WiFi")
	}
	change := func() {
		t.Helper()
		if err := CaptureWiFiChange(t.Context(), db, s.at, s.cfg); err != nil {
			t.Fatal(err)
		}
	}
	s.cfg.Networks[0].Disabled = true
	change()
	s.cfg.Networks[0].Disabled = false
	change()
	s.at = s.at.Add(time.Minute)
	bands["low"] = low
	if r := s.reports(t, db)["home"]; r.States[0] != incomplete || r.Totals[0] != low.Traffic {
		t.Fatal(r)
	}
	bands["high"] = high
	s.save(t, db)
	if r := s.reports(t, db)["home"]; r.States[0] != ready || r.Totals[0] != (openwrt.Traffic{Upload: 200, Download: 400}) {
		t.Fatal(r)
	}
	// 只保留一个频段, 再次扩频后新增频段从本轮启用开始累计.
	s.cfg.Networks[0].Secondary = ""
	delete(bands, "high")
	change()
	s.cfg.Networks[0].Secondary = "high"
	change()
	s.at = s.at.Add(time.Minute)
	high.IfIndex++
	bands["high"] = high
	s.add("home", "low", 3, 4)
	if r := s.reports(t, db)["home"]; r.States[0] != ready || r.Totals[0] != (openwrt.Traffic{Upload: 303, Download: 604}) {
		t.Fatal(r)
	}
}

func TestWiFiTrafficUnobservedBeforeEdit(t *testing.T) {
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "wifi.db"))
	s := wifiCounters()
	high, guest := s.cfg.Traffic["home"].Bands["high"], s.cfg.Traffic["guest"].Bands["low"]
	delete(s.cfg.Traffic["home"].Bands, "high")
	delete(s.cfg.Traffic["guest"].Bands, "low")
	s.save(t, db)
	// 修改其他配置时, 一个热点只有单频读数, 另一个热点的接口完全不可读.
	if err := CaptureWiFiChange(t.Context(), db, s.at, s.cfg); err != nil {
		t.Fatal(err)
	}
	if r := s.reports(t, db); r["guest"].States[0] != loading || r["home"].States[0] != incomplete {
		t.Fatal(r)
	}
	s.at = s.at.Add(time.Minute)
	s.cfg.Traffic["home"].Bands["high"] = high
	s.cfg.Traffic["guest"].Bands["low"] = guest
	s.add("home", "low", 1, 2)
	s.save(t, db)
	s.at = s.at.Add(time.Minute)
	s.add("guest", "low", 3, 4)
	s.add("home", "high", 5, 6)
	r := s.reports(t, db)
	if r["guest"].Totals[0] != (openwrt.Traffic{Upload: 3, Download: 4}) ||
		r["home"].Totals[0] != (openwrt.Traffic{Upload: 6, Download: 8}) {
		t.Fatal(r)
	}
}

func TestWiFiTrafficCalendar(t *testing.T) {
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "wifi.db"))
	s := wifiCounters()
	s.save(t, db)
	for day := range 95 {
		s.at = time.Date(2027, 1, day+1, 0, 0, 3, 0, s.at.Location())
		s.add("home", "low", 1, 2)
		s.add("home", "high", 2, 3)
		s.save(t, db)
	}
	s.at = s.at.Add(time.Minute)
	s.add("home", "low", 3, 5)
	r := s.reports(t, db)["home"]
	if r.ResetAt != nil || len(r.Daily) != 90 || r.Daily[0].Date != s.at.Format(time.DateOnly) {
		t.Fatal(r)
	}
	for i, d := range []uint64{1, 3, 7, 30, 90} {
		if r.States[i] != ready || r.Totals[i] != (openwrt.Traffic{Upload: 3 * d, Download: 5 * d}) {
			t.Fatal(i, r.Totals[i], r.States)
		}
	}
	s.save(t, db)
	s.at = s.at.AddDate(0, 0, 1)
	s.add("home", "low", 100, 100)
	s.save(t, db)
	r = s.reports(t, db)["home"]
	if r.Daily[0].State != incomplete || r.Daily[1].State != incomplete ||
		r.Totals[0].Upload != 0 || r.Totals[2].Upload != 18 {
		t.Fatal(r.Daily[:2], r.Totals)
	}
	if history, err := db.WiFiHistory(t.Context()); err != nil || len(history["group1"].Daily) != 90 {
		t.Fatal(history, err)
	}
}
