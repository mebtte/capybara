package traffic

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

type retentionSource struct {
	*historySource
	fingerprints map[string]string
	removed      []string
	changed      string
}

func retentionFixture(ages ...int) *retentionSource {
	src := &retentionSource{historySource: fixture(), fingerprints: map[string]string{}}
	for _, age := range ages {
		day := cycleStart(src.now).AddDate(0, 0, -age).Format(time.DateOnly)
		src.days = append(src.days, day)
		src.fingerprints[day] = "file:" + day
		src.rows[day] = map[string]openwrt.Traffic{
			macA: {Upload: uint64(age), Download: uint64(age) * 2},
			macB: {Download: 100},
		}
	}
	return src
}

func (s *retentionSource) TrafficFiles(ctx context.Context) (openwrt.TrafficFiles, error) {
	files, err := s.historySource.TrafficFiles(ctx)
	files.Managed = true
	return files, err
}

func (s *retentionSource) TrafficFingerprint(_ context.Context, day string) (string, error) {
	value := s.fingerprints[day]
	if day == s.changed {
		s.fingerprints[day] += "!"
	}
	return value, nil
}

func (s *retentionSource) VerifyTrafficDay(_ context.Context, day, hash string, rows map[string]openwrt.Traffic) error {
	if hash != s.fingerprints[day] {
		return os.ErrInvalid
	}
	return nil
}

func (s *retentionSource) RemoveTrafficDay(_ context.Context, day, hash string) error {
	if hash != s.fingerprints[day] || s.err["remove"] != nil {
		return os.ErrPermission
	}
	s.removed = append(s.removed, day)
	s.days = slices.DeleteFunc(s.days, func(d string) bool { return d == day })
	delete(s.rows, day)
	return nil
}

func openArchive(t *testing.T, path string) *store.Store {
	t.Helper()
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func synced() error { return nil }

type compactLookup struct {
	*store.Store
	read    []string
	written []string
	fail    string
}

func (db *compactLookup) TrafficArchiveFingerprint(ctx context.Context, day string) (string, bool, error) {
	db.read = append(db.read, day)
	if db.fail == day {
		return "", false, os.ErrPermission
	}
	return db.Store.TrafficArchiveFingerprint(ctx, day)
}

func (db *compactLookup) ArchiveTrafficDay(ctx context.Context, day, fingerprint string, rows map[string]store.TrafficCounts) error {
	db.written = append(db.written, day)
	return db.Store.ArchiveTrafficDay(ctx, day, fingerprint, rows)
}

func TestCompactReadsOnlyExpiredFingerprints(t *testing.T) {
	db := &compactLookup{Store: openArchive(t, filepath.Join(t.TempDir(), "data", "stats.db"))}
	s := retentionFixture(4, 3, 2, 2, 1, 0)
	first, second, third := s.days[0], s.days[1], s.days[2]
	db.fail = second
	if n, err := Compact(t.Context(), s, db, synced); n != 1 || err != ErrArchiveWrite ||
		!slices.Equal(db.read, []string{first, second}) || !slices.Equal(s.removed, []string{first}) {
		t.Fatal(n, err, db.read, s.removed)
	}
	db.fail, db.read = "", nil
	if n, err := Compact(t.Context(), s, db, synced); n != 2 || err != nil ||
		!slices.Equal(db.read, []string{second, third}) || !slices.Equal(s.removed, []string{first, second, third}) {
		t.Fatal(n, err, db.read, s.removed)
	}
}

func TestCompactManagedWindow(t *testing.T) {
	ctx := t.Context()
	db := &compactLookup{Store: openArchive(t, filepath.Join(t.TempDir(), "data", "stats.db"))}
	s := &storageSource{retentionSource: retentionFixture(0, 1, 2, 89, 90), available: storageReserve}
	recent, oldest, expired := s.days[2], s.days[3], s.days[4]
	// 自定义目录即使存在过期明细, 也由管理员负责保留策略.
	if n, err := Compact(ctx, s, db, synced); err != nil || n != 0 || len(s.calls) != 0 || len(s.days) != 5 {
		t.Fatal(n, err, s.calls, s.days)
	}
	s.managed = true
	s.changed = expired
	if n, err := Compact(ctx, s, db, synced); err != ErrArchiveRead || n != 2 || !slices.Equal(s.removed, []string{oldest, recent}) {
		t.Fatal(n, err, s.removed)
	}
	// 窗口外的原件也要解析和核验, 仅窗口内的明细需要提交到 SQLite.
	s.changed = ""
	if n, err := Compact(ctx, s, db, synced); err != nil || n != 1 || s.calls[expired] != 2 || len(s.days) != 2 {
		t.Fatal(n, err, s.calls, s.days)
	}
	a, err := db.TrafficArchive(ctx)
	if err != nil || !slices.Equal(db.written, []string{oldest, recent}) || len(a.Days) != 2 ||
		a.Daily[oldest][macA].Upload != 89 || a.Daily[recent][macA].Upload != 2 {
		t.Fatal(db.written, a, err)
	}
}

func TestCompactPreservesReports(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "data", "stats.db")
	db := openArchive(t, path)
	s := retentionFixture(0, 1, 2, 3, 6, 7, 29, 30, 30, 400)
	s.days = append(s.days, "2024-03-02", "invalid")
	h := &History{Resets: db}
	defer h.Stop()
	check := func() {
		t.Helper()
		h.Invalidate()
		r, err := sampled(t, h, s.historySource, macA)
		if err != nil {
			t.Fatal(err)
		}
		for i, want := range []uint64{1, 4, 13, 49, 79} {
			if r.States[i] != ready || r.Totals[i] != (openwrt.Traffic{Upload: want, Download: want * 2}) {
				t.Fatalf("period %d: %+v", i, r)
			}
		}
	}
	check()
	if count, err := Compact(ctx, s, db, synced); count != 7 || err != nil ||
		!slices.Equal(s.days, []string{"2024-03-01", "2024-02-29", "2024-03-02", "invalid"}) {
		t.Fatal(count, err, s.removed)
	}
	check()
	if count, err := Compact(ctx, s, db, synced); count != 0 || err != nil {
		t.Fatal(count, err)
	}
	// 08:00 才进入下一周期, 前一日的原件在此时归档.
	s.now = s.now.Add(time.Second)
	if count, err := Compact(ctx, s, db, synced); count != 1 || err != nil || s.removed[len(s.removed)-1] != "2024-02-29" {
		t.Fatal(count, err, s.removed)
	}
	if _, err := h.Reset(ctx, s, macA); err != nil {
		t.Fatal(err)
	}
	// 本次重置日结束时共上传 9, 重置时已有 1. 再加上新的当天读数 1.
	s.fingerprints["2024-03-02"] = "reset-day"
	s.rows["2024-03-02"] = map[string]openwrt.Traffic{macA: {Upload: 9}}
	s.now = s.now.AddDate(0, 0, 35)
	if _, err := Compact(ctx, s, db, synced); err != nil {
		t.Fatal(err)
	}
	h.Resets = openArchive(t, path)
	r, err := sampled(t, h, s.historySource, macA)
	if err != nil || r.Totals[4].Upload != 9 || r.States[4] != ready {
		t.Fatal(r, err)
	}
	other, err := sampled(t, h, s.historySource, macB)
	if err != nil || other.Totals[ninetyDays].Download != 800 {
		t.Fatal(other, err)
	}
}

func TestCompactPartialFailure(t *testing.T) {
	ctx := t.Context()
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "stats.db"))
	s := retentionFixture(32, 31, 30)
	broken, changed, good := s.days[0], s.days[1], s.days[2]
	s.err[broken] = errors.New("corrupt")
	s.changed = changed
	if count, err := Compact(ctx, s, db, synced); count != 1 || err != ErrArchiveRead || !slices.Equal(s.removed, []string{good}) {
		t.Fatal(count, err, s.removed)
	}
	archive, err := db.TrafficArchive(ctx)
	if err != nil || len(archive.Days) != 1 || archive.Daily[good][macA].Upload != 30 {
		t.Fatal(archive, err)
	}
	delete(s.err, broken)
	s.changed = ""
	if count, err := Compact(ctx, s, db, synced); count != 2 || err != nil {
		t.Fatal(count, err)
	}
	archive, err = db.TrafficArchive(ctx)
	if err != nil || len(archive.Days) != 3 || archive.Daily[broken][macA].Upload != 32 ||
		archive.Daily[changed][macA].Upload != 31 || archive.Daily[good][macA].Upload != 30 {
		t.Fatal(archive, err)
	}
}

func TestCompactFailureKeepsFile(t *testing.T) {
	for _, failure := range []string{"write", "sync", "cleanup"} {
		t.Run(failure, func(t *testing.T) {
			ctx := t.Context()
			path := filepath.Join(t.TempDir(), "data", "stats.db")
			db := openArchive(t, path)
			s := retentionFixture(30)
			day := s.days[0]
			want := ErrArchiveWrite
			syncDB := synced
			switch failure {
			case "write":
				s.rows[day]["invalid"] = openwrt.Traffic{Upload: 1}
			case "sync":
				syncDB = func() error { return os.ErrPermission }
			case "cleanup":
				s.err["remove"] = os.ErrPermission
				want = ErrArchiveCleanup
			}
			if count, err := Compact(ctx, s, db, syncDB); count != 0 || err != want || len(s.removed) != 0 {
				t.Fatal(count, err, s.removed)
			}
			delete(s.err, "remove")
			delete(s.rows[day], "invalid")
			db.Close()
			db = openArchive(t, path)
			h := &History{Resets: db}
			defer h.Stop()
			r, err := sampled(t, h, s.historySource, macA)
			if err != nil || r.Totals[4].Upload != 31 || r.States[4] != ready {
				t.Fatal(r, err)
			}
			if failure != "write" {
				s.fingerprints[day] = "replacement"
				if _, err := Compact(ctx, s, db, synced); err != ErrArchiveRead || len(s.removed) != 0 {
					t.Fatal("changed file", err)
				}
				s.fingerprints[day] = "file:" + day
				s.err[day] = errors.New("already committed")
			}
			if count, err := Compact(ctx, s, db, synced); count != 1 || err != nil {
				t.Fatal(count, err)
			}
			h.Invalidate()
			r, err = sampled(t, h, s.historySource, macA)
			if err != nil || r.Totals[4].Upload != 31 || r.States[4] != ready {
				t.Fatal(r, err)
			}
		})
	}
}

type unavailableTotals struct{ *store.Store }

func (s unavailableTotals) TrafficArchive(context.Context) (store.TrafficArchive, error) {
	return store.TrafficArchive{}, os.ErrPermission
}

func TestArchiveFailurePreservesToday(t *testing.T) {
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "stats.db"))
	s := retentionFixture(1, 30)
	h := &History{Resets: unavailableTotals{db}}
	defer h.Stop()
	r, err := sampled(t, h, s.historySource, macA)
	if err != nil || r.States != [5]string{ready, incomplete, incomplete, incomplete, incomplete} || r.Totals[0].Upload != 1 {
		t.Fatal(r, err)
	}
	h.Resets = db
	h.cache.expires = time.Now().Add(-time.Second)
	if r, err := sampled(t, h, s.historySource, macA); err != nil || r.Totals[4].Upload != 32 {
		t.Fatal(r, err)
	}
	s.rows[s.days[1]][macA] = openwrt.Traffic{Upload: math.MaxUint64}
	if _, err := Compact(t.Context(), s, db, synced); err != nil {
		t.Fatal(err)
	}
	h.Invalidate()
	r, err = sampled(t, h, s.historySource, macA)
	if err != nil || r.States != [5]string{ready, ready, ready, ready, incomplete} || r.Totals[0].Upload != 1 || r.Totals[3].Upload != 2 {
		t.Fatal(r, err)
	}
}
