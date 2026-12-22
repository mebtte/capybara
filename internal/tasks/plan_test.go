package tasks

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestTaskDefinition(t *testing.T) {
	task := Definition{Name: strings.Repeat("磁", 80), Code: strings.Repeat("x", 64<<10), Timeout: 1440}
	for key, path := range map[string]string{"sh": "/bin/sh", "bash": "/bin/bash", "python3": "/usr/bin/python3"} {
		task.Interpreter = key
		if InterpreterPath(key) != path || task.Validate() != nil {
			t.Fatalf("invalid interpreter %s", key)
		}
	}
	for _, change := range []func(*Definition){
		func(d *Definition) { d.Name += "!" },
		func(d *Definition) { d.Name = " " },
		func(d *Definition) { d.Name = "a\nb" },
		func(d *Definition) { d.Code += "x" },
		func(d *Definition) { d.Code = "\t" },
		func(d *Definition) { d.Code = "a\x00b" },
		func(d *Definition) { d.Interpreter = "/tmp/bin" },
		func(d *Definition) { d.Timeout = 0 },
		func(d *Definition) { d.Timeout = 1441 },
		func(d *Definition) { d.Plans = make([]Plan, 33) },
		func(d *Definition) { d.Plans = []Plan{{Kind: "hour", Cron: "0 1 * * *"}} },
	} {
		invalid := task
		change(&invalid)
		if invalid.Validate() == nil {
			t.Error("invalid definition accepted")
		}
	}
}

func TestTaskExpressions(t *testing.T) {
	plans := []Plan{
		{"step", true, "*/12 * * * *"},
		{"hour", true, "10 * * * *"},
		{"daily", true, "  59  23 * *  *\t"},
		{"week", true, "0 3 * * 1,2,3,4,5,6,0"},
		{"month", true, "0 3 31 * *"},
		{"cron", true, "0-50/10\t1,2 * 1-3 1-5"},
		{"daily", false, "1 0 * * *"},
	}
	got, err := Expressions(plans)
	want := []string{"*/12 * * * *", "10 * * * *", "59 23 * * *", "0 3 * * 1,2,3,4,5,6,0", "0 3 31 * *", "0-50/10 1,2 * 1-3 1-5"}
	if err != nil || !slices.Equal(got, want) {
		t.Fatal(got, err)
	}
	for _, p := range []Plan{
		{"other", true, "* * * * *"},
		{"month", true, "0 0 * * *"},
		{"step", true, "*/11 * * * *"},
		{"daily", true, "0 0 1 * *"},
		{"week", true, "0 0 * * 1,1"},
		{"week", true, "0 0 * * 1-5"},
		{"hour", true, "0,5 * * * *"},
	} {
		if _, err := Expressions([]Plan{p}); err == nil {
			t.Error("accepted mismatched plan", p)
		}
	}
}

func TestTaskInvalidCron(t *testing.T) {
	for _, value := range []string{
		"", "* * * *", "* * * * * 1", "*/0 * * * *", "0--0 * * * *", "1/2 * * * *",
		"60 * * * *", "-1 * * * *", "0 24 * * *", "0 0 0 * *", "0 0 * 13 *", "0 0 * * 7",
		"0 0 30 2 *", "0 0 31 4 0-6", "0 0 * * 6-1", "0 0 * * 0,", "0 0 * * */", "0 0 */32 * *",
		"* * * * *\n", "* * * * *\r", "0\v1 * * *", "* * * * *; id", "* * * * * #",
		"* * * * *\x00", "* * * * *" + strings.Repeat(" ", 248),
	} {
		plans := []Plan{{Kind: "cron", Enabled: false, Cron: value}}
		if _, err := Expressions(plans); err == nil {
			t.Errorf("accepted unsafe cron %q", value)
		}
		if _, err := Preview(plans, time.Now()); err == nil {
			t.Errorf("preview accepted unsafe cron %q", value)
		}
	}
}

func TestTaskPreview(t *testing.T) {
	for _, tc := range []struct {
		zone  string
		start string
		cron  string
		want  []string
	}{
		{"Asia/Shanghai", "2026-12-21T20:29:59Z", "*/15 * * * *", []string{"2026-12-22 04:30 +0800", "2026-12-22 04:45 +0800", "2026-12-22 05:00 +0800"}},
		{"UTC", "2026-12-21T00:00:00Z", "0 0 */2 * *", []string{"2026-12-22 00:00 +0000", "2026-12-24 00:00 +0000", "2026-12-26 00:00 +0000"}},
		{"UTC", "2026-12-21T00:00:00Z", "0 0 25 * 1", []string{"2026-12-25 00:00 +0000", "2026-12-28 00:00 +0000", "2027-01-04 00:00 +0000"}},
		{"UTC", "2096-02-29T00:00:00Z", "0 0 29 2 *", []string{"2104-02-29 00:00 +0000", "2108-02-29 00:00 +0000", "2112-02-29 00:00 +0000"}},
		{"America/New_York", "2026-11-01T04:00:00Z", "30 1 * * *", []string{"2026-11-01 01:30 -0400", "2026-11-01 01:30 -0500", "2026-11-02 01:30 -0500"}},
		{"America/New_York", "2026-03-07T00:00:00Z", "30 2 * * *", []string{"2026-03-07 02:30 -0500", "2026-03-09 02:30 -0400", "2026-03-10 02:30 -0400"}},
	} {
		loc, err := time.LoadLocation(tc.zone)
		if err != nil {
			t.Fatal(err)
		}
		start, err := time.Parse(time.RFC3339, tc.start)
		if err != nil {
			t.Fatal(err)
		}
		p := Plan{Kind: "cron", Enabled: true, Cron: tc.cron}
		plans := []Plan{p, p, {"cron", false, "* * * * *"}}
		next, err := Preview(plans, start.In(loc))
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, at := range next {
			got = append(got, time.Unix(at, 0).In(loc).Format("2006-01-02 15:04 -0700"))
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s in %s: got %v, want %v", tc.cron, tc.zone, got, tc.want)
		}
	}
	if next, err := Preview([]Plan{{"daily", false, "0 1 * * *"}}, time.Now()); err != nil || next == nil || len(next) != 0 {
		t.Fatal("disabled plans should return []", next, err)
	}
}
