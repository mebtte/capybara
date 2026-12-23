package proxy

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTrafficSnapshot(t *testing.T) {
	m := &Manager{root: t.TempDir()}
	if s, err := m.Traffic(t.Context()); err != nil || s.Enabled || s.Epoch != "" {
		t.Fatal(s, err)
	}
	const id = "s0123456789abcdef"
	c := Config{Secret: randomHex(32), Subscriptions: []Subscription{{ID: id, Name: "改名后", URL: "https://example.org/secret"}}}
	write := func(path string, v any) {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil || os.WriteFile(path, b, 0600) != nil {
			t.Fatal(path, err)
		}
	}
	dir := filepath.Join(m.root, "run")
	if err := directory(dir); err != nil {
		t.Fatal(err)
	}
	write(m.path(configFile), c)
	record := coreMap{"Source": "dns", "Subscription": id, "Name": "删除前", "Mark": 0x10000100, "Upload": 12, "Download": 34}
	frozen := coreMap{"Epoch": strings.Repeat("a", 24), "Stopped": true, "Entries": []coreMap{record}}
	write(filepath.Join(dir, "meter.json"), frozen)
	s, err := m.Traffic(t.Context())
	if err != nil || len(s.Counts) != 1 || s.Counts[0].Name != "改名后" || s.Counts[0].Upload != 12 || s.Counts[0].Download != 34 {
		t.Fatal(s, err)
	}
	c.Subscriptions = nil
	write(m.path(configFile), c)
	s, err = m.Traffic(t.Context())
	if err != nil || len(s.Counts) != 1 || s.Counts[0].Name != "删除前" || len(s.Subscriptions) > 0 {
		t.Fatal(s, err)
	}
	record["Source"] = "unknown"
	write(filepath.Join(dir, "meter.json"), frozen)
	if _, err := m.Traffic(t.Context()); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	write(m.path(journalFile), true)
	if _, err := m.Traffic(t.Context()); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
}
