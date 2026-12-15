package usage

import "testing"

func hits(n int) *int { return &n }

func TestSummarizeExcludesSelfAndInternal(t *testing.T) {
	entries := []Entry{
		{TS: "2026-10-30T06:00:00Z", Cmd: "context search", Out: 100, Hits: hits(2)},
		{TS: "2026-10-30T06:00:01Z", Cmd: "context search", Out: 50, Hits: hits(0)},
		{TS: "2026-10-30T06:00:02Z", Cmd: "ls", Exit: 1, Out: 10, Hits: hits(0)},
		{TS: "2026-10-30T06:00:03Z", Cmd: "gain", Out: 999},
		{TS: "2026-10-30T06:00:04Z", Cmd: "context status set", Source: SourceInternal, Out: 999},
	}

	rep := Summarize(entries, false)
	if rep.Calls != 3 || rep.Failures != 1 || rep.Out != 160 {
		t.Fatalf("report = %+v", rep)
	}
	if rep.ExcludedSelf != 1 || rep.ExcludedInternal != 1 {
		t.Fatalf("excluded = %d self, %d internal", rep.ExcludedSelf, rep.ExcludedInternal)
	}
	if rep.HitsReported != 3 || rep.HitsFound != 1 {
		t.Fatalf("hits = %d of %d", rep.HitsFound, rep.HitsReported)
	}
	if len(rep.Commands) != 2 {
		t.Fatalf("commands = %+v", rep.Commands)
	}
	if rep.Commands[0].Command != "context search" || rep.Commands[0].Calls != 2 {
		t.Fatalf("rows are most-used first: %+v", rep.Commands)
	}

	all := Summarize(entries, true)
	if all.Calls != 5 || all.ExcludedSelf != 0 || all.ExcludedInternal != 0 {
		t.Fatalf("--all report = %+v", all)
	}
}

func TestSummarizeTieOrderIsStable(t *testing.T) {
	entries := []Entry{
		{TS: "2026-10-30T06:00:00Z", Cmd: "read"},
		{TS: "2026-10-30T06:00:01Z", Cmd: "b64"},
	}
	rep := Summarize(entries, false)
	if rep.Commands[0].Command != "b64" || rep.Commands[1].Command != "read" {
		t.Fatalf("tie order = %+v", rep.Commands)
	}
}

func TestSummarizeDistinguishesExecutableIdentityAndReadsLegacyEntries(t *testing.T) {
	report := Summarize([]Entry{
		{Cmd: "read"},
		{Cmd: "read", Executable: "sdt"},
		{Cmd: "read", Executable: "sdtx"},
		{Cmd: "gain", Executable: "sdtx"},
		{Cmd: "gain", Executable: "sdt"},
	}, false)
	if report.Calls != 4 || report.ExcludedSelf != 1 {
		t.Fatalf("calls=%d excluded self=%d", report.Calls, report.ExcludedSelf)
	}
	if len(report.Commands) != 4 {
		t.Fatalf("commands = %+v", report.Commands)
	}
	seen := map[string]int{}
	for _, row := range report.Commands {
		seen[row.Executable+":"+row.Command] = row.Calls
	}
	for _, identity := range []string{":read", "sdt:read", "sdtx:read", "sdtx:gain"} {
		if seen[identity] != 1 {
			t.Errorf("identity %q has %d calls; rows=%+v", identity, seen[identity], report.Commands)
		}
	}
}

func TestSummarizeCountsOnlyReportedHits(t *testing.T) {
	entries := []Entry{
		{TS: "2026-10-30T06:00:00Z", Cmd: "context search", Hits: hits(0)},
		{TS: "2026-10-30T06:00:01Z", Cmd: "context search"},
		{TS: "2026-10-30T06:00:02Z", Cmd: "context search", Hits: hits(4)},
	}
	rep := Summarize(entries, false)
	if rep.HitsReported != 2 || rep.HitsFound != 1 {
		t.Fatalf("a call that reported nothing must not count as a miss: %+v", rep)
	}
}

func TestSummarizeDurationAndPeakRSS(t *testing.T) {
	zeroRSS := int64(0)
	largeRSS := int64(4096)
	entries := []Entry{
		{Cmd: "read", MS: 0, RSSBytes: &zeroRSS},
		{Cmd: "read", MS: 10, RSSBytes: &largeRSS},
		{Cmd: "gain", MS: 100, RSSBytes: &largeRSS},
		{Cmd: "internal", MS: 200, Source: SourceInternal, RSSBytes: &largeRSS},
	}

	report := Summarize(entries, false)
	if report.MinMS != 0 || report.MeanMS != 5 || report.MaxMS != 10 {
		t.Fatalf("duration summary = %d/%.1f/%d, want 0/5/10", report.MinMS, report.MeanMS, report.MaxMS)
	}
	if report.PeakRSSBytes == nil || *report.PeakRSSBytes != largeRSS {
		t.Fatalf("peak RSS = %v, want %d", report.PeakRSSBytes, largeRSS)
	}
	if len(report.Commands) != 1 {
		t.Fatalf("commands = %+v, want only read", report.Commands)
	}
	row := report.Commands[0]
	if row.MinMS != 0 || row.MeanMS != 5 || row.MaxMS != 10 {
		t.Fatalf("command duration = %d/%.1f/%d, want 0/5/10", row.MinMS, row.MeanMS, row.MaxMS)
	}
	if row.PeakRSSBytes == nil || *row.PeakRSSBytes != largeRSS {
		t.Fatalf("command peak RSS = %v, want %d", row.PeakRSSBytes, largeRSS)
	}

	all := Summarize(entries, true)
	if all.Calls != 4 || all.PeakRSSBytes == nil || *all.PeakRSSBytes != largeRSS {
		t.Fatalf("--all summary = %+v", all)
	}
}

func TestSummarizeEmptyAndUnavailableRSS(t *testing.T) {
	empty := Summarize(nil, false)
	if empty.Calls != 0 || empty.PeakRSSBytes != nil || len(empty.Commands) != 0 {
		t.Fatalf("empty summary = %+v", empty)
	}
	legacy := Summarize([]Entry{{Cmd: "read"}}, false)
	if legacy.PeakRSSBytes != nil || legacy.Commands[0].PeakRSSBytes != nil {
		t.Fatalf("legacy summary should have unavailable RSS: %+v", legacy)
	}
}

func TestSummarizeResourceMetrics(t *testing.T) {
	alloc1, alloc2 := int64(100), int64(250)
	user1, user2 := int64(4), int64(7)
	system1, system2 := int64(3), int64(2)
	peak1, peak2 := 85.0, 170.0
	report := Summarize([]Entry{
		{Cmd: "read", GoAllocatedBytes: &alloc1, CPUUserMS: &user1, CPUSystemMS: &system1, CPUPeakPercent: &peak1},
		{Cmd: "read", GoAllocatedBytes: &alloc2, CPUUserMS: &user2, CPUSystemMS: &system2, CPUPeakPercent: &peak2},
	}, false)
	row := report.Commands[0]
	if report.GoAllocatedBytes == nil || *report.GoAllocatedBytes != 350 || report.CPUUserMS == nil || *report.CPUUserMS != 11 || report.CPUSystemMS == nil || *report.CPUSystemMS != 5 || report.CPUPeakPercent == nil || *report.CPUPeakPercent != 170 {
		t.Fatalf("report metrics = %+v", report)
	}
	if row.GoAllocatedBytes == nil || *row.GoAllocatedBytes != 350 || row.CPUUserMS == nil || *row.CPUUserMS != 11 || row.CPUSystemMS == nil || *row.CPUSystemMS != 5 || row.CPUPeakPercent == nil || *row.CPUPeakPercent != 170 {
		t.Fatalf("command metrics = %+v", row)
	}
}

func TestSummarizePreservesRecordedZeroAgainstUnavailableMetrics(t *testing.T) {
	zero := int64(0)
	report := Summarize([]Entry{{Cmd: "one", CPUUserMS: &zero}, {Cmd: "two"}}, false)
	if report.CPUUserMS == nil || *report.CPUUserMS != 0 || report.CPUSystemMS != nil {
		t.Fatalf("zero and unavailable metrics collapsed: %+v", report)
	}
	first, second := report.Commands[0], report.Commands[1]
	if first.Command != "one" || first.CPUUserMS == nil || *first.CPUUserMS != 0 || second.CPUUserMS != nil {
		t.Fatalf("per-command zero and unavailable metrics collapsed: %+v", report.Commands)
	}
}
