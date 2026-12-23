package meter

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNFTStableBinding(t *testing.T) {
	var state nftState
	a := Binding{Key: Key{"d1", "s1"}, Name: "首个"}
	b := Binding{Key: Key{"d2", "s1"}, Name: "首个"}
	c := Binding{Key: Key{"d1", "s2"}, Name: "新订阅"}
	marks, err := state.merge([]Binding{a, b, a}, true)
	if err != nil || len(marks) != 2 || marks[a.Key] != 0x10000100 || marks[b.Key] != 0x10000200 {
		t.Fatal(marks, err)
	}
	next, err := state.merge([]Binding{c}, true)
	if err != nil || len(next) != 1 || next[c.Key] != 0x10000300 || len(state.Entries) != 3 {
		t.Fatal(next, state, err)
	}
	a.Name = "更名"
	again, err := state.merge([]Binding{b, a}, true)
	if err != nil || again[a.Key] != marks[a.Key] || again[b.Key] != marks[b.Key] || state.Entries[0].Name != a.Name {
		t.Fatal(again, state, err)
	}
	for _, v := range []Binding{
		{Key: a.Key, Mark: marks[b.Key]},
		{Key: Key{"d3", "s1"}, Mark: marks[a.Key]},
		{Key: Key{"d3", "s1"}, Mark: 0x10000000},
		{Key: Key{"d3", "s1"}, Mark: 0x10000501},
		{Key: Key{"d3", "s1"}, Mark: 0x20000500},
		{Key: Key{"d3", "s1"}, Mark: 0x50000500},
		{Key: Key{"", "s1"}, Mark: 0x10000500},
	} {
		if _, err := state.merge([]Binding{v}, false); !errors.Is(err, errNFTConflict) {
			t.Fatal("accepted conflict", v, err)
		}
	}
}

func TestNFTBatchAndCounts(t *testing.T) {
	s := nftState{}
	s.reset()
	key := Key{"untrusted", "subscription"}
	if _, err := s.merge([]Binding{{Key: key, Name: "\nflush ruleset"}}, true); err != nil {
		t.Fatal(err)
	}
	s.Entries[0].Upload = 1234
	s.Entries[0].Download = 5678
	script, err := s.batch("")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ct mark set ct mark & 0xef0000ff | 0x10000100", "counter packets 0 bytes 1234", "counter packets 0 bytes 5678", "vmap @dispatch", "0x10000100 : goto m10000100"} {
		if !strings.Contains(script, want) {
			t.Fatal(want, script)
		}
	}
	if strings.Contains(script, "untrusted") || strings.Contains(script, "flush ruleset") {
		t.Fatal(script)
	}
	const up = `counter packets 20 bytes 18446744073709551615 comment "up_10000100"`
	const down = `counter packets 1 bytes 60 comment "down_10000100"`
	const table = "0x10000100 : goto m10000100\n" + up + "\n" + down
	s.Installed = 1
	if err := s.readCounts(table); err != nil || s.Entries[0].Upload != math.MaxUint64 || s.Entries[0].Download != 60 {
		t.Fatal(s, err)
	}
	if batch, err := s.batch(table); err != nil || batch != "" {
		t.Fatal(batch, err)
	}
	for _, bad := range []string{"", up, down, table + up, table + down, strings.Replace(table, "51615", "51616", 1), strings.ReplaceAll(table, "10000100", "10000200")} {
		if s.readCounts(bad) == nil {
			t.Fatal("malformed counters", bad)
		}
	}
	if _, err := s.batch(strings.Replace(table, "goto m10000100", "goto m10000200", 1)); err == nil {
		t.Fatal("accepted inconsistent map")
	}
	if _, err := s.merge([]Binding{{Key: Key{"d2", "s1"}}}, true); err != nil {
		t.Fatal(err)
	}
	if err := s.readCounts(table); err != nil {
		t.Fatal("retained snapshot lost on interrupted append", err)
	}
	batch, err := s.batch(table)
	if err != nil || strings.Contains(batch, "m10000100") || !strings.Contains(batch, "m10000200") {
		t.Fatal(batch, err)
	}
}

func TestNFTRouteConflict(t *testing.T) {
	for mark, conflict := range map[string]bool{
		"0x20000000/0x20000000": false,
		"0x40000000/0x40000000": false,
		"0x80/0xff":             false,
		"1":                     false,
		"0x10000100":            true,
		"0x10000000/0x10000000": true,
		"0x200/0x3f00":          true,
		"0/0xff00":              true,
		"0/0":                   false,
		"0x1/invalid":           true,
		"invalid":               true,
	} {
		rules := "0: from all lookup local\n100: from all fwmark " + mark + " lookup 101\n"
		if nftRouteConflict(rules) != conflict {
			t.Fatal(mark)
		}
	}
}

func TestNFTStoppedCheckpointAndLock(t *testing.T) {
	dir, ctx := t.TempDir(), t.Context()
	if _, err := Read(ctx, dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := Stop(ctx, dir); err != nil {
		t.Fatal(err)
	}
	locked, err := nftLock(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	wait, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancel()
	_, err = Read(wait, dir)
	locked()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}

	// 模拟面板与独立服务同时登记来源, 在各自锁内读取最近一次提交.
	const clients = 6
	done := make(chan error, clients)
	for i := range clients {
		go func() {
			done <- withNFT(ctx, dir, func(m *nftMeter) error {
				if m.state.Epoch == "" {
					m.state.reset()
				}
				b := Binding{Key: Key{fmt.Sprint(i), "s"}}
				if _, err := m.state.merge([]Binding{b}, true); err != nil {
					return err
				}
				m.state.Entries[len(m.state.Entries)-1].Upload = uint64(i)
				return m.save()
			})
		}()
	}
	for range clients {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	snap, err := Read(ctx, dir)
	if err != nil || len(snap.Counts) != clients || snap.Epoch == "" {
		t.Fatal(snap, err)
	}
	for _, e := range snap.Counts {
		if e.Source != fmt.Sprint(e.Upload) {
			t.Fatal(e)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "meter.json"), []byte(`{"Epoch":"invalid"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(ctx, dir); !errors.Is(err, errNFTConflict) {
		t.Fatal(err)
	}
}
