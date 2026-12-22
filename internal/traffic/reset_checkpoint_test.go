package traffic

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

// 将 nlbwmon 的内存读数和最近一次落盘的计数分开, 模拟突然断电.
type checkpointSource struct {
	*historySource
	disk    openwrt.Traffic
	commits int
	fail    bool
}

func (s *checkpointSource) CommitTraffic(_ context.Context, day, mac string, baseline openwrt.Traffic) error {
	s.commits++
	if day != cycleStart(s.now).Format(time.DateOnly) || mac != macA || baseline != s.rows[""][mac] {
		return errors.New("wrong checkpoint")
	}
	if s.fail {
		return errors.New("disk full")
	}
	s.disk = s.rows[""][mac]
	return nil
}

func TestResetCheckpointPowerLoss(t *testing.T) {
	const mb = 1_000_000
	for name, immediate := range map[string]bool{"immediate": true, "delayed": false} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			path := filepath.Join(t.TempDir(), "data", "traffic.db")
			db := openArchive(t, path)
			h := &History{Resets: db}
			s := &checkpointSource{historySource: fixture(), disk: openwrt.Traffic{Download: 100 * mb}}
			s.now = s.now.Add(-time.Hour)
			s.rows[""][macA] = openwrt.Traffic{Download: 160 * mb}
			if pending, err := h.Reset(ctx, s, macA); err != nil || pending {
				t.Fatal(pending, err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}

			// 重启只恢复磁盘计数. 分别在新流量产生前或产生后首次查看.
			s.now = s.now.Add(10 * time.Minute)
			s.rows[""][macA] = s.disk
			boot := &History{Resets: openArchive(t, path)}
			defer boot.Stop()
			check := func(today, history uint64) {
				t.Helper()
				r, err := boot.Report(ctx, s, macA)
				if err != nil || r.ResetAt == nil || s.commits != 1 {
					t.Fatal(r, err, s.commits)
				}
				for i, value := range r.Totals {
					want := history
					if i == 0 {
						want = today
					}
					if r.States[i] != ready || value != (openwrt.Traffic{Download: want}) {
						t.Fatalf("period %d: %+v", i, r)
					}
				}
			}
			if immediate {
				check(0, 0)
			}
			s.rows[""][macA] = openwrt.Traffic{Download: s.disk.Download + 50*mb}
			check(50*mb, 50*mb)
			// 等待重置当期的后台空间检查完成, 再更换模拟目录.
			waitScan(t, boot)
			// 换日后当天归零, 其余四档都应保留这 50 MB.
			s.now = s.now.AddDate(0, 0, 1)
			s.days = []string{"2024-03-01"}
			s.rows[s.days[0]], s.rows[""] = s.rows[""], map[string]openwrt.Traffic{}
			if _, err := boot.Report(ctx, s, macA); err != nil {
				t.Fatal(err)
			}
			waitScan(t, boot)
			check(0, 50*mb)
		})
	}
}

func TestResetCheckpointFailurePreservesArchive(t *testing.T) {
	ctx := t.Context()
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "traffic.db"))
	h := &History{Resets: db}
	defer h.Stop()
	s := &checkpointSource{historySource: fixture(), fail: true}
	start := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	old := store.TrafficReset{At: start.Unix(), Day: "2024-01-01", Upload: 7, Download: 9}
	if err := db.SetTrafficReset(ctx, macA, old); err != nil {
		t.Fatal(err)
	}
	counts := store.TrafficCounts{Upload: 123, Download: 456}
	if err := db.ArchiveTrafficDay(ctx, "2024-01-02", "saved", map[string]store.TrafficCounts{macA: counts}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Report(ctx, s, macA); err != nil || s.commits != 0 {
		t.Fatal("ordinary read", err, s.commits)
	}
	waitScan(t, h)
	if _, err := h.Reset(ctx, s, macA); !errors.Is(err, ErrResetCheckpoint) || s.commits != 1 {
		t.Fatal(err, s.commits)
	}
	if reset, err := db.TrafficReset(ctx, macA); err != nil || reset != old {
		t.Fatal(reset, err)
	}
	if saved, err := db.TrafficArchive(ctx); err != nil || saved.Daily["2024-01-02"][macA] != counts || saved.Days["2024-01-02"] != "saved" {
		t.Fatal(saved, err)
	}
}

func TestResetCheckpointPendingRetry(t *testing.T) {
	ctx := t.Context()
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "traffic.db"))
	counts := store.TrafficCounts{Download: 500}
	if err := db.ArchiveTrafficDay(ctx, "2024-01-01", "saved", map[string]store.TrafficCounts{macA: counts, macB: counts}); err != nil {
		t.Fatal(err)
	}
	h := &History{Resets: db}
	defer h.Stop()
	s := &checkpointSource{historySource: fixture()}
	s.rows[""], s.err[""] = nil, openwrt.ErrInvalidTrafficSample
	if pending, err := h.Reset(ctx, s, macA); err != nil || !pending || s.commits != 0 {
		t.Fatal(pending, err, s.commits)
	}
	old, err := db.TrafficReset(ctx, macA)
	if err != nil || !old.Pending || old.Day != "2024-03-01" {
		t.Fatal(old, err)
	}
	s.rows[""] = map[string]openwrt.Traffic{macA: {Upload: 10, Download: 20}}
	s.err[""], s.fail = nil, true
	if _, err := h.Report(ctx, s, macA); !errors.Is(err, ErrResetCheckpoint) || s.commits != 1 {
		t.Fatal(err, s.commits)
	}
	if got, err := db.TrafficReset(ctx, macA); err != nil || got != old {
		t.Fatal(got, err)
	}
	if a, err := db.TrafficArchive(ctx); err != nil || a.Daily["2024-01-01"][macA] != counts || a.Daily["2024-01-01"][macB] != counts {
		t.Fatal("lost archive before confirmation", a, err)
	}
	// 跨周期恢复后, 以第一份落盘成功的样本所在的文件日期为准.
	s.now = s.now.Add(time.Second)
	s.fail = false
	if r, err := h.Report(ctx, s, macA); err != nil || r.Totals[0] != (openwrt.Traffic{}) || s.commits != 2 {
		t.Fatal(r, err, s.commits)
	}
	if got, err := db.TrafficReset(ctx, macA); err != nil || got.Pending || got.Day != "2024-03-02" || got.Upload != 10 || got.Download != 20 {
		t.Fatal(got, err)
	}
	if a, err := db.TrafficArchive(ctx); err != nil || len(a.Daily["2024-01-01"]) != 1 || a.Daily["2024-01-01"][macB] != counts {
		t.Fatal("unexpected archive after confirmation", a, err)
	}
	s.rows[""][macA] = openwrt.Traffic{Upload: 13, Download: 29}
	if r, err := h.Report(ctx, s, macA); err != nil || r.Totals[0] != (openwrt.Traffic{Upload: 3, Download: 9}) || s.commits != 2 {
		t.Fatal(r, err, s.commits)
	}
}
