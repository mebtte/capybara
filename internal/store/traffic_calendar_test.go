package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestTrafficCalendarTransaction(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "data", "traffic.db")
	db := openStore(t, path)
	reader := openStore(t, path)
	today := time.Date(2026, 12, 31, 0, 0, 0, 0, time.FixedZone("CST", 8*3600))
	day := TrafficCalendarDay{At: today, Since: today, Complete: true, Rows: map[string]TrafficCounts{archiveMAC: {Upload: 15}}}
	if err := db.AdvanceTrafficCalendar(ctx, "", day, nil); err != nil {
		t.Fatal(err)
	}
	previous := day.At.Format(time.DateOnly)
	day.At = day.At.AddDate(0, 0, 1)
	finish := func(resets map[string]TrafficReset) TrafficCalendarDay {
		return TrafficCalendarDay{Rows: map[string]TrafficCounts{archiveMAC: {Upload: 32}}, Complete: true}
	}
	// 已经结算旧行但新基准无效, 回滚后其它进程仍能读到完整的原快照.
	day.Rows = map[string]TrafficCounts{"bad": {Download: 8}}
	if err := db.AdvanceTrafficCalendar(ctx, previous, day, finish); !errors.Is(err, errTrafficArchive) {
		t.Fatal(err)
	}
	old, err := reader.TrafficCalendar(ctx, previous, archiveMAC)
	if err != nil || old.Latest != previous || old.Days[previous].Rows[archiveMAC].Upload != 15 {
		t.Fatal(old, err)
	}
	day.Rows = map[string]TrafficCounts{archiveMAC: {Upload: 12}, otherMAC: {Upload: 3}}
	for _, writer := range []*Store{db, reader} {
		if err := writer.AdvanceTrafficCalendar(ctx, previous, day, finish); err != nil {
			t.Fatal(err)
		}
	}
	saved, err := reader.TrafficCalendar(ctx, previous, archiveMAC)
	if err != nil || saved.Days[previous].Rows[archiveMAC].Upload != 32 || len(saved.Days[saved.Latest].Rows) != 1 {
		t.Fatal(saved, err)
	}
	// 原件提交后发生中断时, 同一指纹可重试, 已结算日期只保存一份字节数.
	for range 2 {
		if err := db.ArchiveTrafficDay(ctx, previous, "fingerprint", day.Rows); err != nil {
			t.Fatal(err)
		}
	}
	archive, err := reader.TrafficArchive(ctx)
	if err != nil || archive.Days[previous] != "fingerprint" || archive.Daily[previous] != nil {
		t.Fatal(archive, err)
	}
	if err := db.SetTrafficReset(ctx, archiveMAC, TrafficReset{At: day.At.Unix() + 60, Day: saved.Latest}); err != nil {
		t.Fatal(err)
	}
	saved, err = reader.TrafficCalendar(ctx, previous, "")
	if err != nil || len(saved.Days[previous].Rows) != 0 || len(saved.Days[saved.Latest].Rows) != 1 || saved.Days[saved.Latest].Rows[otherMAC].Upload != 3 {
		t.Fatal(saved, err)
	}
}
