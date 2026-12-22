package traffic

import (
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/openwrt"
)

func TestDeviceRateDeltas(t *testing.T) {
	at := time.Date(2026, 3, 1, 23, 59, 56, 0, time.UTC)
	online := []string{macA, macB}
	prev := rateSample{}.next(at, []string{macA}, map[string]openwrt.Traffic{macA: {Download: 10, Upload: 20}})
	if len(prev.values) != 0 {
		t.Fatal("first sample", prev.values)
	}
	current := map[string]openwrt.Traffic{macA: {Download: 20, Upload: 21}, macB: {Download: 900}}
	next := prev.next(at.Add(2500*time.Millisecond), online, current)
	if len(next.values) != 1 || next.values[macA] != (Rate{Download: 4, Upload: 0.4}) {
		t.Fatal(next.values)
	}
	if got := prev.next(at.Add(4*time.Second), online, current); len(got.values) != 0 {
		t.Fatal("crossed midnight", got.values)
	}
	missing := prev.next(at.Add(time.Second), online, nil)
	if got := missing.next(at.Add(3*time.Second), online, current); len(got.values) != 0 {
		t.Fatal("counters reappeared", got.values)
	}
	current[macA] = openwrt.Traffic{Download: 30, Upload: 1}
	if got := prev.next(at.Add(2*time.Second), online, current); len(got.values) != 0 {
		t.Fatal("counter reset", got.values)
	}
}

func TestDeviceRatesSharedSampling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := new(History)
		defer h.Stop()
		s := fixture()
		rows := []openwrt.Device{{MAC: macA, Online: true}, {MAC: macB, Online: true}}
		online := []string{macA, macB}
		h.SevenDayTotals(t.Context(), s, rows)
		if rates, err := h.Rates(t.Context(), s, online); err != nil || len(rates) != 0 || s.calls[""] != 1 {
			t.Fatal("reuse list sample", rates, s.calls, err)
		}
		time.Sleep(2 * time.Second)
		s.rows[""][macA] = openwrt.Traffic{Download: 1026, Upload: 257}
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				rates, err := h.Rates(t.Context(), s, online)
				if err != nil || len(rates) != 2 || rates[macA] != (Rate{Download: 512, Upload: 128}) || rates[macB] != (Rate{}) {
					t.Error(rates, err)
				}
			})
		}
		wg.Wait()
		if rates, err := h.Rates(t.Context(), s, online[:1]); err != nil || len(rates) != 1 || s.calls[""] != 2 {
			t.Fatal("batch", rates, s.calls, err)
		}
		time.Sleep(7 * time.Second)
		if rates, err := h.Rates(t.Context(), s, online); len(rates) != 0 || err != nil {
			t.Fatal("stale baseline", rates, err)
		}
		time.Sleep(2 * time.Second)
		s.err[""] = openwrt.ErrNLBWMismatch
		if _, err := h.Rates(t.Context(), s, online); !errors.Is(err, openwrt.ErrNLBWMismatch) || h.rates.counters != nil {
			t.Fatal("config changed", h.rates, err)
		}
		s.err[""] = nil
		s.daily = false
		if _, err := h.Rates(t.Context(), s, online); !errors.Is(err, ErrNotDaily) {
			t.Fatal(err)
		}
		s.daily = true
		if _, err := h.Rates(t.Context(), s, online); err != nil {
			t.Fatal(err)
		}
		time.Sleep(idleTimeout + time.Second)
		synctest.Wait()
		if h.rates.counters != nil {
			t.Fatal("idle cache retained")
		}
	})
}
