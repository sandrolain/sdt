package cmd

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseWorklogReportSelector(t *testing.T) {
	tests := []struct {
		name  string
		day   string
		month string
		valid bool
	}{
		{name: "valid day", day: "2026-11-29", valid: true},
		{name: "valid month", month: "2026-11", valid: true},
		{name: "missing selector"},
		{name: "both selectors", day: "2026-11-29", month: "2026-11"},
		{name: "invalid day", day: "2026-02-30"},
		{name: "invalid month", month: "2026-13"},
		{name: "noncanonical day", day: "2026-1-09"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseWorklogReportSelector(tt.day, tt.month)
			if tt.valid && err != nil {
				t.Fatalf("parseWorklogReportSelector() error = %v", err)
			}
			if !tt.valid && err == nil {
				t.Fatal("parseWorklogReportSelector() unexpectedly succeeded")
			}
		})
	}
}

func TestWorklogReportDailyJSONAndFallback(t *testing.T) {
	runInTempDir(t)
	writeCtxDoc(t, "context/worklog/20261129-230000-alpha.md", "---\nkind: worklog\nsummary: first entry\ncreated: 2026-11-30T01:00:00Z\n---\nbody\n")
	writeCtxDoc(t, "context/worklog/20261130-010000-next-day.md", "---\nkind: worklog\nsummary: next day\ncreated: 2026-11-30T01:00:00Z\n---\nbody\n")
	writeCtxDoc(t, "context/worklog/legacy-entry.md", "---\nkind: worklog\nsummary: legacy entry\ncreated: 2026-11-29T04:30:00Z\n---\nbody\n")
	writeCtxDoc(t, "context/worklog/undated.md", "---\nkind: worklog\nsummary: undated entry\n---\nbody\n")

	out := execute(t, contextWorklogReportCmd, nil, "--day", "2026-11-29", "--format", "json")
	var report worklogReport
	if err := json.Unmarshal(out, &report); err != nil {
		t.Fatalf("decode report: %v\n%s", err, out)
	}
	if report.Day != "2026-11-29" || len(report.Entries) != 2 || report.Unassigned != 1 {
		t.Fatalf("report = %#v, want day entries and unassigned count", report)
	}
	if report.Entries[0].Slug != "legacy-entry" || report.Entries[1].Slug != "alpha" {
		t.Errorf("entry order/slugs = %#v", report.Entries)
	}
	if report.Entries[1].Date != "2026-11-29" || report.Entries[1].Summary != "first entry" {
		t.Errorf("path date should win over UTC created date: %#v", report.Entries[1])
	}
	if strings.Contains(string(out), "next-day") || strings.Contains(string(out), "undated entry") {
		t.Errorf("daily report included out-of-day or unassigned content:\n%s", out)
	}
}

func TestWorklogReportMonthlyTextGroupsByDay(t *testing.T) {
	runInTempDir(t)
	writeCtxDoc(t, "context/worklog/20261130-090000-late-day.md", "---\nkind: worklog\nsummary: second day\ncreated: 2026-11-30T09:00:00Z\n---\nbody\n")
	writeCtxDoc(t, "context/worklog/20261101-090000-first-day.md", "---\nkind: worklog\nsummary: first day\ncreated: 2026-11-01T09:00:00Z\n---\nbody\n")
	writeCtxDoc(t, "context/worklog/20261201-090000-next-month.md", "---\nkind: worklog\nsummary: next month\ncreated: 2026-12-01T09:00:00Z\n---\nbody\n")

	out := string(execute(t, contextWorklogReportCmd, nil, "--month", "2026-11"))
	firstDay := strings.Index(out, "2026-11-01")
	secondDay := strings.Index(out, "2026-11-30")
	if firstDay < 0 || secondDay < 0 || firstDay >= secondDay {
		t.Fatalf("monthly report did not group days chronologically:\n%s", out)
	}
	if !strings.Contains(out, "first day") || !strings.Contains(out, "second day") || strings.Contains(out, "next month") {
		t.Fatalf("monthly report entries are wrong:\n%s", out)
	}
}

func TestWorklogReportEmptyPeriod(t *testing.T) {
	runInTempDir(t)
	writeCtxDoc(t, "context/worklog/20261130-090000-other-day.md", "---\nkind: worklog\nsummary: other day\ncreated: 2026-11-30T09:00:00Z\n---\nbody\n")
	out := string(execute(t, contextWorklogReportCmd, nil, "--day", "2026-11-29"))
	if !strings.Contains(out, "No worklog entries.") || !strings.Contains(out, "Unassigned worklogs: 0") {
		t.Fatalf("unexpected empty report:\n%s", out)
	}
}

func TestWorklogReportYAML(t *testing.T) {
	runInTempDir(t)
	writeCtxDoc(t, "context/worklog/20261129-090000-yaml-entry.md", "---\nkind: worklog\nsummary: yaml output\ncreated: 2026-11-29T09:00:00Z\n---\nbody\n")
	out := string(execute(t, contextWorklogReportCmd, nil, "--day", "2026-11-29", "--format", "yaml"))
	if !strings.Contains(out, `date: "2026-11-29"`) || !strings.Contains(out, "summary: yaml output") || !strings.Contains(out, "path: context/worklog/20261129-090000-yaml-entry.md") {
		t.Fatalf("unexpected YAML report:\n%s", out)
	}
}
