package traffic

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
)

type storageSource struct {
	*retentionSource
	available uint64
	managed   bool
	missing   bool
}

func (s *storageSource) TrafficFiles(context.Context) (openwrt.TrafficFiles, error) {
	available := s.available
	return openwrt.TrafficFiles{Days: s.days, Managed: s.managed, Missing: s.missing, Available: &available}, nil
}

func TestStorageWarningAndRecovery(t *testing.T) {
	var log bytes.Buffer
	ctx := diagnostics.New(&log, &log).Context(t.Context())
	h := new(History)
	defer h.Stop()
	s := &storageSource{retentionSource: retentionFixture(0, 1, 2, 3, 3, 45), managed: true}
	poll := func() Report {
		t.Helper()
		r, err := h.Report(ctx, s, macA)
		if err != nil {
			t.Fatal(err)
		}
		waitScan(t, h)
		return r
	}
	refresh := func() Report {
		t.Helper()
		h.mu.Lock()
		if h.cache != nil {
			h.cache.expires = time.Now().Add(-time.Second)
		}
		h.mu.Unlock()
		poll()
		return poll()
	}
	// 每个日期计一次. 给日龄为 2 的文件保留完整的调度窗口, 零字节也能触发低空间提示.
	for range 2 {
		r := refresh()
		if r.Storage == nil || r.Storage.OverdueDays != 2 || r.Storage.LowSpaceBytes == nil || *r.Storage.LowSpaceBytes != 0 ||
			r.States[ninetyDays] != ready || r.Totals[ninetyDays].Upload != 52 {
			t.Fatal(r, r.Storage)
		}
	}
	if strings.Count(log.String(), "archive_overdue") != 1 || strings.Count(log.String(), "archive_space") != 1 ||
		!strings.Contains(log.String(), `"sizeBytes":0`) {
		t.Fatal(log.String())
	}
	s.available = storageReserve
	if w := refresh().Storage; w == nil || w.LowSpaceBytes != nil || w.OverdueDays != 2 {
		t.Fatal(w)
	}
	s.days = s.days[:3]
	if w := refresh().Storage; w != nil || strings.Count(log.String(), `"result":"recovered"`) != 2 {
		t.Fatal(w, log.String())
	}
	s.managed = false
	s.days = append(s.days, "2020-01-01")
	if w := refresh().Storage; w != nil {
		t.Fatal("custom retention", w)
	}
}

func TestStorageWarningReadFailure(t *testing.T) {
	var m storageMonitor
	ctx := t.Context()
	zero := uint64(0)
	m.update(ctx, openwrt.TrafficFiles{Managed: true, Available: &zero}, []archiveDay{{age: 31}}, nil)
	m.update(ctx, openwrt.TrafficFiles{}, nil, errors.New("directory unavailable"))
	m.update(ctx, openwrt.TrafficFiles{Missing: true}, nil, nil)
	if m.warning == nil || m.warning.OverdueDays != 1 || m.warning.LowSpaceBytes == nil {
		t.Fatal(m.warning)
	}
}

func TestStorageAfterReset(t *testing.T) {
	ctx := t.Context()
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "traffic.db"))
	h := &History{Resets: db}
	defer h.Stop()
	s := &storageSource{retentionSource: retentionFixture(31), managed: true, available: storageReserve - 1}
	if pending, err := h.Reset(ctx, s, macA); pending || err != nil {
		t.Fatal(pending, err)
	}
	if _, err := h.Report(ctx, s, macA); err != nil {
		t.Fatal(err)
	}
	waitScan(t, h)
	r, err := h.Report(ctx, s, macA)
	if err != nil || r.Storage == nil || r.Storage.OverdueDays != 1 || r.Storage.LowSpaceBytes == nil ||
		r.States[ninetyDays] != ready || s.calls[s.days[0]] != 0 || h.cache != nil {
		t.Fatal(r, err, s.calls)
	}
}

func TestCompactLowSpace(t *testing.T) {
	var log bytes.Buffer
	ctx := diagnostics.New(&log, &log).Context(t.Context())
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "traffic.db"))
	s := &storageSource{retentionSource: retentionFixture(31), managed: true, available: 1024}
	// 提交后同步失败, 过期文件仍计入积压. 下次归档应直接清理, 日统计保持一份.
	if n, err := Compact(ctx, s, db, func() error { return errors.New("failed sync") }); err != ErrArchiveWrite || n != 0 || len(s.removed) > 0 {
		t.Fatal(n, err, s.removed)
	}
	if !strings.Contains(log.String(), "archive_space") {
		t.Fatal(log.String())
	}
	h := &History{Resets: db}
	defer h.Stop()
	if _, err := h.Report(ctx, s, macA); err != nil {
		t.Fatal(err)
	}
	waitScan(t, h)
	if r, err := h.Report(ctx, s, macA); err != nil || r.Storage == nil || r.Storage.OverdueDays != 1 || r.Totals[ninetyDays].Upload != 32 {
		t.Fatal(r, err)
	}
	if n, err := Compact(ctx, s, db, synced); n != 1 || err != nil || len(s.removed) != 1 {
		t.Fatal(n, err, s.removed)
	}
}
