package dnsstats

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"capybara/internal/dnsstats/model"
	"capybara/internal/rebootlock"
	"capybara/internal/store"
)

func fixture(t *testing.T) (Collector, *store.Store) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "db", "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return Collector{Dir: filepath.Join(t.TempDir(), "run"), Archive: db.ArchiveDNS,
		Rules: func(context.Context) (model.Snapshot, error) { return model.Snapshot{}, os.ErrNotExist },
		DoH: func(context.Context, time.Time, model.DoHState) (model.DoHState, []model.Minute, error) {
			return model.DoHState{}, nil, nil
		},
	}, db
}

func total(points []model.Minute) model.Minute {
	var v model.Minute
	for _, p := range points {
		v.Add(p)
	}
	return v
}

func TestLiveAndArchivedCounts(t *testing.T) {
	ctx := t.Context()
	c, db := fixture(t)
	start := time.Date(2026, 12, 2, 11, 58, 0, 0, time.UTC)
	at := start.Unix()
	s := model.Snapshot{StartedAt: 1, Minutes: []model.Minute{{At: at, Rules: true, Queries: 6, Blocked: 2, Allowed: 1, Mapped: 1,
		Sources: map[string]uint64{"feed": 2}, Hits: map[string]uint64{"exact:host.example": 1}, SubscriptionHits: map[string]uint64{"feed": 3},
		Domains: map[string]uint64{"ads.example": 2}, Devices: map[string]uint64{"192.0.2.10": 2}}}}
	c.Rules = func(context.Context) (model.Snapshot, error) { return s, nil }
	c.DoH = func(_ context.Context, now time.Time, prev model.DoHState) (model.DoHState, []model.Minute, error) {
		if prev.At != 0 {
			return prev, nil, nil
		}
		return model.DoHState{At: at}, []model.Minute{{At: at, DoH: true, Checks: 2, Healthy: 1, Upstream: true, Requests: 5, Failures: 1, LatencyMS: 17, LatencyCount: 1}}, nil
	}
	tick := func(d time.Duration) {
		t.Helper()
		if err := c.Collect(ctx, start.Add(d)); err != nil {
			t.Fatal(err)
		}
	}
	tick(0)
	tick(5 * time.Second)
	buf, err := os.ReadFile(filepath.Join(c.Dir, fileName))
	if err != nil {
		t.Fatal(err)
	}
	z, err := zlib.NewReader(bytes.NewReader(buf))
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	data, err := io.ReadAll(z)
	if err != nil || !bytes.Contains(data, []byte("ads.example")) || !bytes.Contains(data, []byte("192.0.2.10")) {
		t.Fatal("采样文件缺少增强统计", err)
	}
	s.Minutes[0].Queries++
	s.Minutes[0].Blocked++
	s.Minutes[0].Domains["ads.example"]++
	s.Minutes[0].Devices["192.0.2.10"]++
	for i := 0; i < 2; i++ {
		r := c.Report(ctx, db, start.Add(10*time.Second), 7)
		if !r.Live || total(r.Points).Queries != 7 || r.Sources["feed"] != 2 {
			t.Fatal("预览重复累计", total(r.Points))
		}
		checkDNSRank(t, r, 3)
	}
	tick(10 * time.Second)
	s.StartedAt = 2
	s.Minutes[0] = model.Minute{At: at, Rules: true, Queries: 3, Blocked: 1, Sources: map[string]uint64{"manual": 1},
		Domains: map[string]uint64{"ads.example": 1}, Devices: map[string]uint64{"192.0.2.10": 1}}
	tick(35 * time.Second)
	s.Minutes = nil
	tick(8 * time.Minute)
	for period, n := range map[string]int{"1d": 1, "3d": 3, "7d": 7, "30d": 30, "90d": 90} {
		w, ok := Period(period)
		r := c.Report(ctx, db, start.Add(9*time.Minute), w)
		v := total(r.Points)
		if !ok || len(r.Points) != n || r.Warning != "" || v.Queries != 10 || v.Blocked != 4 || v.Requests != 5 || v.Healthy != 1 || v.Checks != 2 || !v.Upstream || v.Domains != nil || v.Devices != nil || r.Hits["exact:host.example"] != 1 || r.Sources["feed"] != 2 || r.Sources["manual"] != 1 || r.SubscriptionHits["feed"] != 3 {
			t.Fatal(period, v, r.Warning, r.Sources, r.SubscriptionHits, r.Hits)
		}
		checkDNSRank(t, r, 4)
	}
}

func checkDNSRank(t *testing.T, r Report, count uint64) {
	t.Helper()
	if len(r.Domains) != 1 || r.Domains[0] != (model.Ranking{Name: "ads.example", Count: count}) ||
		len(r.Devices) != 1 || r.Devices[0].Ranking != (model.Ranking{Name: "192.0.2.10", Count: count}) {
		t.Fatal(r.Domains, r.Devices)
	}
}

func TestRetryInterruptedArchive(t *testing.T) {
	ctx := t.Context()
	c, db := fixture(t)
	start := time.Date(2026, 12, 2, 11, 59, 0, 0, time.UTC)
	c.Rules = func(context.Context) (model.Snapshot, error) {
		return model.Snapshot{StartedAt: 1, Minutes: []model.Minute{{At: start.Unix(), Rules: true, Queries: 9}}}, nil
	}
	if err := c.Collect(ctx, start); err != nil {
		t.Fatal(err)
	}
	now := start.Add(7 * time.Minute)
	c.Rules = func(context.Context) (model.Snapshot, error) { return model.Snapshot{}, os.ErrNotExist }
	problem := errors.New("interrupted")
	w, _ := Period("1d")
	// 分别在数据库提交之前, 提交之后与清理之前中断, 观察读取和重试.
	for _, commit := range []bool{false, true, true} {
		c.Archive = func(ctx context.Context, until time.Time, rows []model.Minute) error {
			if commit {
				if err := db.ArchiveDNS(ctx, until, rows); err != nil {
					return err
				}
			}
			return problem
		}
		if err := c.Collect(ctx, now); !errors.Is(err, problem) {
			t.Fatal(err)
		}
		if got := total(c.Report(ctx, db, now, w).Points).Queries; got != 9 {
			t.Fatal(got)
		}
	}
	c.Archive = db.ArchiveDNS
	for range 2 {
		if err := c.Collect(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(c.Dir, fileName)); !os.IsNotExist(err) {
		t.Fatal("停用后仍有待归档文件", err)
	}
	if got := total(c.Report(ctx, db, now, w).Points).Queries; got != 9 {
		t.Fatal(got)
	}
}

func TestCollectorLockAndMissingSamples(t *testing.T) {
	c, db := fixture(t)
	ctx := t.Context()
	if err := privateDir(c.Dir); err != nil {
		t.Fatal(err)
	}
	lock, err := rebootlock.Exclusive(filepath.Join(c.Dir, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := c.Collect(ctx, now); !errors.Is(err, rebootlock.ErrBusy) {
		t.Fatal(err)
	}
	lock.Close()
	c.Rules = func(context.Context) (model.Snapshot, error) {
		return model.Snapshot{StartedAt: 1, Minutes: []model.Minute{{At: now.Unix() / 60 * 60, Rules: true}}}, nil
	}
	if err := c.Collect(ctx, now); err != nil {
		t.Fatal(err)
	}
	r := c.Report(ctx, db, now, 7)
	if !r.Points[6].Rules || r.Points[5].Rules || r.Points[6].Upstream || r.Points[6].DoH {
		t.Fatal(r.Points[6])
	}
	if r := c.Report(ctx, db, now.Add(4*time.Minute), 7); r.Warning == "" {
		t.Fatal("采样中断缺少提示")
	}
}
