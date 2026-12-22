package traffic

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

// 在 SQLite 已提交、原文件尚在时直接结束进程, 验证重新打开数据库后的两条路径.
func TestCompactPowerLoss(t *testing.T) {
	const key = "CAPYBARA_TEST_ARCHIVE_CUT"
	s := retentionFixture(2)
	if path := os.Getenv(key); path != "" {
		db := openArchive(t, path)
		_, err := Compact(t.Context(), s, db, func() error {
			return syscall.Kill(os.Getpid(), syscall.SIGKILL)
		})
		t.Fatal("expected SIGKILL", err)
	}
	path := filepath.Join(t.TempDir(), "data", "history.db")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCompactPowerLoss$")
	cmd.Env = append(os.Environ(), key+"="+path)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL || ctx.Err() != nil {
		t.Fatal(err, string(out))
	}
	db := openArchive(t, path)
	h := &History{Resets: db}
	defer h.Stop()
	day := s.days[0]
	for i := 0; i < 2; i++ {
		h.Invalidate()
		r, err := sampled(t, h, s.historySource, macA)
		if err != nil || r.States[ninetyDays] != ready || r.Totals[ninetyDays].Upload != 3 || r.Totals[1].Upload != 3 || s.calls[day] != 0 {
			t.Fatal(i, r, err, s.calls)
		}
		if n, err := Compact(ctx, s, db, synced); err != nil || n != 1-i {
			t.Fatal(i, n, err)
		}
	}
}

type pruneFailure struct{ *store.Store }

func (pruneFailure) PruneTraffic(context.Context, string, []string) error {
	return os.ErrPermission
}

func TestCompactRetriesPruneWithoutFiles(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "data", "history.db")
	db := openArchive(t, path)
	s := retentionFixture(89)
	if n, err := Compact(ctx, s, db, synced); err != nil || n != 1 || len(s.days) != 0 {
		t.Fatal(n, err, s.days)
	}
	// 当地 08:00 后归档跨过 90 天边界. 后续进程在空目录下重试清理.
	s.now = s.now.Add(time.Second)
	if n, err := Compact(ctx, s, pruneFailure{db}, synced); n != 0 || err != ErrArchiveWrite {
		t.Fatal(n, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = openArchive(t, path)
	for range 2 {
		if n, err := Compact(ctx, s, db, synced); err != nil || n != 0 {
			t.Fatal(n, err)
		}
		if a, err := db.TrafficArchive(ctx); err != nil || len(a.Days) != 0 || len(a.Daily) != 0 {
			t.Fatal(a, err)
		}
	}
}

func TestCompactExpiredReplacement(t *testing.T) {
	ctx := t.Context()
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "history.db"))
	s := retentionFixture(89)
	day := s.days[0]
	hash := s.fingerprints[day]
	s.err["remove"] = os.ErrPermission
	if n, err := Compact(ctx, s, db, synced); n != 0 || err != ErrArchiveCleanup {
		t.Fatal(n, err)
	}
	// 原件未清理完已跨出窗口. 过期统计应回收, 再次运行仍须核对提交时的指纹.
	s.now = s.now.Add(time.Second)
	delete(s.err, "remove")
	s.fingerprints[day] = "replacement"
	for range 2 {
		if n, err := Compact(ctx, s, db, synced); n != 0 || err != ErrArchiveRead || len(s.removed) != 0 {
			t.Fatal(n, err, s.removed)
		}
		if a, err := db.TrafficArchive(ctx); err != nil || a.Days[day] != hash || len(a.Daily) != 0 {
			t.Fatal(a, err)
		}
	}
	s.fingerprints[day] = hash
	if n, err := Compact(ctx, s, db, synced); n != 1 || err != nil || s.calls[day] != 1 {
		t.Fatal(n, err, s.calls)
	}
	if a, err := db.TrafficArchive(ctx); err != nil || len(a.Days) != 0 {
		t.Fatal(a, err)
	}
}

func TestCompactRebuildsFingerprintOnlyDay(t *testing.T) {
	ctx := t.Context()
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "history.db"))
	s := retentionFixture(30)
	day := s.days[0]
	// 模拟旧版只保留指纹, 原件尚在的日期. 由原件补齐每日统计后再清理.
	if err := db.ArchiveTrafficDay(ctx, day, s.fingerprints[day], nil); err != nil {
		t.Fatal(err)
	}
	if err := db.PruneTraffic(ctx, "2024-03-01", []string{day}); err != nil {
		t.Fatal(err)
	}
	if n, err := Compact(ctx, s, db, synced); err != nil || n != 1 || s.calls[day] != 1 {
		t.Fatal(n, err, s.calls)
	}
	if a, err := db.TrafficArchive(ctx); err != nil || a.Daily[day][macA].Upload != 30 {
		t.Fatal(a, err)
	}
}

// 在后台任务取得日期清单和读取旧文件之间完成一次独立归档.
type movedArchive struct {
	*retentionSource
	move func() error
}

func (s *movedArchive) TrafficDay(ctx context.Context, day string) (map[string]openwrt.Traffic, error) {
	if day != "" && s.move != nil {
		move := s.move
		s.move = nil
		if err := move(); err != nil {
			return nil, err
		}
		return nil, os.ErrNotExist
	}
	return s.historySource.TrafficDay(ctx, day)
}

func TestCompactDuringHistoryScan(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "history.db")
	reader, writer := openArchive(t, path), openArchive(t, path)
	ctx := t.Context()
	s := &movedArchive{retentionSource: retentionFixture(35)}
	s.move = func() error {
		_, err := Compact(ctx, s.retentionSource, writer, synced)
		return err
	}
	h := &History{Resets: reader}
	defer h.Stop()
	for i := 0; i < 3; i++ {
		r, err := h.Report(ctx, s, macA)
		if err != nil || (r.States[ninetyDays] == ready && r.Totals[ninetyDays].Upload != 36) ||
			(i == 2 && r.States[ninetyDays] != ready) || r.Totals[0].Upload != 1 {
			t.Fatal(i, r, err)
		}
		waitScan(t, h)
	}
	if len(s.removed) != 1 {
		t.Fatal(s.removed)
	}
}

func TestCompactResetAfterTimezoneChange(t *testing.T) {
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "stats.db"))
	s := retentionFixture(0)
	h := &History{Resets: db}
	defer h.Stop()
	ctx := t.Context()
	s.rows[""][macA] = openwrt.Traffic{Upload: 100}
	if _, err := h.Reset(ctx, s, macA); err != nil {
		t.Fatal(err)
	}
	s.rows["2024-03-01"][macA] = openwrt.Traffic{Upload: 105}
	s.rows[""][macA] = openwrt.Traffic{Upload: 1}
	s.now = s.now.AddDate(0, 0, 35).In(time.FixedZone("west", -8*3600))
	for range 2 {
		h.Invalidate()
		r, err := sampled(t, h, s.historySource, macA)
		if err != nil || r.Totals[ninetyDays].Upload != 6 || r.States[ninetyDays] != ready {
			t.Fatal(r, err)
		}
		if _, err := Compact(ctx, s, db, synced); err != nil {
			t.Fatal(err)
		}
	}
}

// 暂停服务和目录切换时只能确认本地统计已过期, 仍需保留待核对原件的指纹.
func TestCompactPrunesBeforeArchiveRecovery(t *testing.T) {
	ctx := t.Context()
	for _, condition := range []string{"missing", "custom", "stopped", "write"} {
		t.Run(condition, func(t *testing.T) {
			db := openArchive(t, filepath.Join(t.TempDir(), "data", "daily.db"))
			s := &storageSource{retentionSource: retentionFixture(89, 1), managed: true}
			old := s.days[0]
			s.err["remove"] = os.ErrPermission
			if _, err := Compact(ctx, s, db, synced); err != ErrArchiveCleanup {
				t.Fatal(err)
			}
			s.now = s.now.Add(time.Second)
			delete(s.err, "remove")
			s.fingerprints[old] = "replacement"
			var want error
			switch condition {
			case "missing":
				s.missing = true
			case "custom":
				s.managed = false
			case "stopped":
				s.err["daily"] = openwrt.ErrNLBWStopped
				want = openwrt.ErrNLBWStopped
			case "write":
				s.rows[s.days[1]]["invalid"] = openwrt.Traffic{Upload: 1}
				want = ErrArchiveWrite
			}
			if n, err := Compact(ctx, s, db, synced); n != 0 || err != want {
				t.Fatal(n, err)
			}
			if a, err := db.TrafficArchive(ctx); err != nil || a.Days[old] != "file:"+old || len(a.Daily) != 0 {
				t.Fatal(a, err)
			}
			s.missing, s.managed = false, true
			delete(s.err, "daily")
			delete(s.rows[s.days[1]], "invalid")
			if n, err := Compact(ctx, s, db, synced); n != 1 || err != ErrArchiveRead || len(s.days) != 1 || s.days[0] != old {
				t.Fatal(n, err, s.days)
			}
		})
	}
}
