package openwrt

import (
	"errors"
	"testing"
)

func TestDNSCronSchedules(t *testing.T) {
	s := newTestCron(t)
	ctx := t.Context()
	s.enabled, s.running = true, true
	s.writeTable(t, "# other\n")
	original, err := s.client.SubscriptionSyncSchedule(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.client.SetDNSUpdates(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := s.client.SetSubscriptionSyncSchedule(ctx, true, original.Revision); err != nil {
		t.Fatal(err)
	}
	s.checkTable(t, "# other\n"+updateDNSCommand.line()+"\n"+feedsCommand.line()+"\n")
	if err := s.client.SetSubscriptionSyncSchedule(ctx, false, original.Revision); !errors.Is(err, ErrRuleSyncChanged) {
		t.Fatal(err)
	}
	if err := s.client.SetDNSUpdates(ctx, false); err != nil {
		t.Fatal(err)
	}
	if on, err := s.client.SubscriptionSyncEnabled(); !on || err != nil {
		t.Fatal(on, err)
	}
	s.checkTable(t, "# other\n"+feedsCommand.line()+"\n")
	s.writeTable(t, updateDNSCommand.line()+" --changed\n")
	if err := s.client.SetDNSUpdates(ctx, true); !errors.Is(err, ErrCronConflict) {
		t.Fatal(err)
	}
}
