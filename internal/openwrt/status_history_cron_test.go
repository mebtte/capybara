package openwrt

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestStatusSampleCronResumesAnInterruptedReload(t *testing.T) {
	s := newTestCron(t)
	db := filepath.Join(filepath.Dir(s.path), "history.db")
	if err := os.WriteFile(db, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if !persistentTrafficTarget(db) {
		t.Skip("requires a persistent filesystem")
	}
	const other = "1 2 * * * /usr/bin/custom\n"
	line := statusHistoryCommand.line(db) + "\n"
	if err := os.WriteFile(s.path, []byte(line+other), 0600); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(filepath.Dir(s.path), ".capybara-status-history.pending")
	if err := installManagedFile(marker, statusHistoryReload); err != nil {
		t.Fatal(err)
	}
	s.running, s.enabled = true, true
	s.fail = func(action string) bool { s.fail = nil; return action == "reload" }
	if err := s.ensureStatusHistory(t.Context(), db); !errors.Is(err, ErrCronStopped) {
		t.Fatal("expected retry", err)
	}
	for range 2 {
		if err := s.ensureStatusHistory(t.Context(), db); err != nil {
			t.Fatal(err)
		}
	}
	if found, err := managedCronPending(marker, statusHistoryReload); found || err != nil {
		t.Fatal(found, err)
	}
	if body, err := os.ReadFile(s.path); string(body) != line+other || err != nil ||
		!slices.Equal(s.changes, []string{"reload", "reload"}) {
		t.Fatal(string(body), s.changes, err)
	}
	if err := os.WriteFile(s.path, []byte("# "+line+other), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.ensureStatusHistory(t.Context(), db); !errors.Is(err, ErrCronConflict) {
		t.Fatal("changed schedule was taken over", err)
	}
}
