package dnsstats

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"capybara/internal/dnsstats/model"
)

func TestMinuteBoundaryDuringRead(t *testing.T) {
	c, db := fixture(t)
	start := time.Date(2026, 12, 5, 9, 59, 59, 0, time.UTC)
	next := start.Unix() + 1
	c.Rules = func(context.Context) (model.Snapshot, error) {
		return model.Snapshot{StartedAt: 1, Minutes: []model.Minute{{At: next, Rules: true, Queries: 4}}}, nil
	}
	for _, now := range []time.Time{start, start.Add(time.Second), start.Add(time.Minute)} {
		if err := c.Collect(t.Context(), now); err != nil {
			t.Fatal(err)
		}
	}
	r := c.Report(t.Context(), db, start.Add(time.Minute), 7)
	if got := total(r.Points).Queries; got != 4 {
		t.Fatalf("跨分钟采样得到 %d", got)
	}
}

func TestLateRetryKeepsCompleteArchive(t *testing.T) {
	c, db := fixture(t)
	ctx := t.Context()
	start := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	// 10:00 和 10:59 两次采样. 11:06 数据落库后中断, 直到 12:07 才能恢复.
	for _, minute := range []int{0, 59} {
		now := start.Add(time.Duration(minute) * time.Minute)
		c.Rules = func(context.Context) (model.Snapshot, error) {
			return model.Snapshot{StartedAt: 1, Minutes: []model.Minute{{At: now.Unix(), Rules: true, Queries: 4, Blocked: 4,
				Domains: map[string]uint64{"ads.example": 4}, Devices: map[string]uint64{"192.0.2.10": 4}}}}, nil
		}
		if err := c.Collect(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	c.Rules = func(context.Context) (model.Snapshot, error) { return model.Snapshot{}, os.ErrNotExist }
	stop := errors.New("已提交")
	c.Archive = func(ctx context.Context, until time.Time, rows []model.Minute) error {
		if err := db.ArchiveDNS(ctx, until, rows); err != nil {
			return err
		}
		return stop
	}
	now := start.Add(66 * time.Minute)
	if err := c.Collect(ctx, now); !errors.Is(err, stop) {
		t.Fatal(err)
	}
	w, _ := Period("7d")
	if r := c.Report(ctx, db, now, w); r.Warning == "" || total(r.Points).Queries != 8 {
		t.Fatal(r.Warning, total(r.Points))
	} else {
		checkDNSRank(t, r, 8)
	}
	c.Archive = db.ArchiveDNS
	now = start.Add(127 * time.Minute)
	if err := c.Collect(ctx, now); err != nil {
		t.Fatal(err)
	}
	if r := c.Report(ctx, db, now, w); r.Warning != "" || total(r.Points).Queries != 8 {
		t.Fatal(r.Warning, total(r.Points))
	} else {
		checkDNSRank(t, r, 8)
	}
}

func TestLargeMinuteCache(t *testing.T) {
	c := Collector{Dir: filepath.Join(t.TempDir(), "run")}
	if err := privateDir(c.Dir); err != nil {
		t.Fatal(err)
	}
	keys := map[string]uint64{}
	for i := range 512 {
		keys[fmt.Sprintf("exact:%03d.%sorg", i, strings.Repeat(strings.Repeat("a", 60)+".", 4))] = 1
	}
	start := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC).Unix()
	p := pending{At: start + 65*60, Minutes: map[int64]*model.Minute{}}
	for i := range 66 {
		at := start + int64(i)*60
		row := model.Minute{At: at, Rules: true, Queries: 512, Hits: keys}
		p.Minutes[at] = &row
		if i >= 60 {
			p.Previous = append(p.Previous, row)
		}
	}
	if err := c.save(p); err != nil {
		t.Fatal(err)
	}
	loaded, err := c.load()
	if err != nil || len(loaded.Minutes) != 66 || len(loaded.Previous) != 6 || len(loaded.Minutes[start].Hits) != 512 {
		t.Fatal(err, len(loaded.Minutes), len(loaded.Previous))
	}
	p.Previous = append(p.Previous, model.Minute{})
	if err := c.save(p); err == nil {
		t.Fatal("写入无法读回的游标")
	}
	if _, err := c.load(); err != nil {
		t.Fatal("原始缓存被破坏", err)
	}
}
