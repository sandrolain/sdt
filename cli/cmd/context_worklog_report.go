package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/sandrolain/sdt/internal/contextwiki"
	"github.com/sandrolain/sdt/internal/ctxquery"
	"github.com/spf13/cobra"
)

type worklogReportSelector struct {
	day   string
	month string
}

type worklogReportEntry struct {
	Date      string `json:"date" yaml:"date"`
	Timestamp string `json:"timestamp" yaml:"timestamp"`
	Slug      string `json:"slug" yaml:"slug"`
	Summary   string `json:"summary,omitempty" yaml:"summary,omitempty"`
	Path      string `json:"path" yaml:"path"`
	sortAt    time.Time
}

type worklogReport struct {
	Day        string               `json:"day,omitempty" yaml:"day,omitempty"`
	Month      string               `json:"month,omitempty" yaml:"month,omitempty"`
	Entries    []worklogReportEntry `json:"entries" yaml:"entries"`
	Unassigned int                  `json:"unassigned" yaml:"unassigned"`
}

var contextWorklogCmd = &cobra.Command{
	Use:   "worklog",
	Short: "Worklog operations",
	Args:  cobra.NoArgs,
}

var contextWorklogReportCmd = &cobra.Command{
	Use:   "report",
	Short: "Report worklog entries by day or month",
	Long: `List existing worklog entries for one calendar day or one month.
Monthly reports group entries by day. Reports are read-only and do not write
summary files.

Examples:
  sdt context worklog report --day 2026-11-29
  sdt context worklog report --month 2026-11 --format json`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		selector, err := parseWorklogReportSelector(
			getStringFlag(cmd, "day", false),
			getStringFlag(cmd, "month", false),
		)
		if err != nil {
			return err
		}
		report, err := collectWorklogReport(selector)
		if err != nil {
			return err
		}
		return outputWorklogReport(cmd, report)
	},
}

func init() {
	contextWorklogReportCmd.Flags().String("day", "", "Calendar date to report (YYYY-MM-DD)")
	contextWorklogReportCmd.Flags().String("month", "", "Calendar month to report (YYYY-MM)")
	contextWorklogCmd.AddCommand(contextWorklogReportCmd)
}

func parseWorklogReportSelector(day, month string) (worklogReportSelector, error) {
	if (day == "") == (month == "") {
		return worklogReportSelector{}, fmt.Errorf("provide exactly one of --day YYYY-MM-DD or --month YYYY-MM")
	}
	if day != "" {
		parsed, err := time.Parse("2006-01-02", day)
		if err != nil || parsed.Format("2006-01-02") != day {
			return worklogReportSelector{}, fmt.Errorf("invalid --day %q: want a valid YYYY-MM-DD date", day)
		}
		return worklogReportSelector{day: day}, nil
	}
	parsed, err := time.Parse("2006-01", month)
	if err != nil || parsed.Format("2006-01") != month {
		return worklogReportSelector{}, fmt.Errorf("invalid --month %q: want a valid YYYY-MM month", month)
	}
	return worklogReportSelector{month: month}, nil
}

func collectWorklogReport(selector worklogReportSelector) (result worklogReport, retErr error) {
	report := worklogReport{Day: selector.day, Month: selector.month, Entries: []worklogReportEntry{}}
	worklogType, ok := ctxTypeLookup(ctxTypeWorklog)
	if !ok {
		return worklogReport{}, errors.New("worklog document type is not registered")
	}
	worklogs, err := listContextFiles(worklogType)
	if err != nil {
		return worklogReport{}, err
	}
	root, err := os.OpenRoot(".")
	if err != nil {
		return worklogReport{}, fmt.Errorf("open project root: %w", err)
	}
	defer func() {
		if closeErr := root.Close(); closeErr != nil && retErr == nil {
			retErr = fmt.Errorf("close project root: %w", closeErr)
		}
	}()
	for _, path := range worklogs {
		file, readErr := root.Open(path)
		if readErr != nil {
			return worklogReport{}, fmt.Errorf("read worklog %s: %w", path, readErr)
		}
		content, readErr := io.ReadAll(file)
		closeErr := file.Close()
		if readErr != nil {
			return worklogReport{}, fmt.Errorf("read worklog %s: %w", path, readErr)
		}
		if closeErr != nil {
			return worklogReport{}, fmt.Errorf("close worklog %s: %w", path, closeErr)
		}
		entry, assigned := worklogReportEntryFor(path, string(content))
		if !assigned {
			report.Unassigned++
			continue
		}
		if selector.day != "" && entry.Date != selector.day {
			continue
		}
		if selector.month != "" && !strings.HasPrefix(entry.Date, selector.month) {
			continue
		}
		report.Entries = append(report.Entries, entry)
	}
	sort.Slice(report.Entries, func(i, j int) bool {
		left, right := report.Entries[i], report.Entries[j]
		if left.Date != right.Date {
			return left.Date < right.Date
		}
		if !left.sortAt.Equal(right.sortAt) {
			return left.sortAt.Before(right.sortAt)
		}
		return left.Path < right.Path
	})
	return report, nil
}

func worklogReportEntryFor(path, content string) (worklogReportEntry, bool) {
	base := strings.TrimSuffix(filepath.Base(path), sdtMarkdownExt)
	slug := base
	if len(base) >= len("20060102-150405") {
		prefix := base[:len("20060102-150405")]
		parsed, err := time.Parse("20060102-150405", prefix)
		suffix := base[len(prefix):]
		if err == nil && (suffix == "" || strings.HasPrefix(suffix, "-")) {
			return worklogReportEntry{
				Date:      parsed.Format("2006-01-02"),
				Timestamp: prefix,
				Slug:      strings.TrimPrefix(suffix, "-"),
				Summary:   contextwiki.FrontmatterField(content, "summary"),
				Path:      filepath.ToSlash(path),
				sortAt:    parsed,
			}, true
		}
	}

	created := ctxquery.ParseTimestamp(contextwiki.FrontmatterField(content, "created"))
	if created.IsZero() {
		return worklogReportEntry{Slug: slug, Path: filepath.ToSlash(path)}, false
	}
	return worklogReportEntry{
		Date:      created.Format("2006-01-02"),
		Timestamp: created.Format(time.RFC3339),
		Slug:      slug,
		Summary:   contextwiki.FrontmatterField(content, "summary"),
		Path:      filepath.ToSlash(path),
		sortAt:    created,
	}, true
}

func outputWorklogReport(cmd *cobra.Command, report worklogReport) error {
	switch getFormat(cmd) {
	case fmtJSON:
		out, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			return err
		}
		outputBytes(cmd, out)
	case fmtYAML:
		out, err := yaml.Marshal(report)
		if err != nil {
			return err
		}
		outputBytes(cmd, out)
	default:
		outputString(cmd, worklogReportText(report))
	}
	return nil
}

func worklogReportText(report worklogReport) string {
	var b strings.Builder
	if report.Day != "" {
		fmt.Fprintf(&b, "Worklog report for %s\n", report.Day)
	} else {
		fmt.Fprintf(&b, "Worklog report for %s\n", report.Month)
	}
	if len(report.Entries) == 0 {
		b.WriteString("No worklog entries.\n")
	} else {
		currentDate := ""
		for _, entry := range report.Entries {
			if report.Month != "" && entry.Date != currentDate {
				currentDate = entry.Date
				fmt.Fprintf(&b, "\n%s\n", currentDate)
			}
			fmt.Fprintf(&b, "  %s  %s\n", entry.Timestamp, entry.Slug)
			if entry.Summary != "" {
				fmt.Fprintf(&b, "    %s\n", strings.ReplaceAll(entry.Summary, "\n", "\n    "))
			}
			fmt.Fprintf(&b, "    %s\n", entry.Path)
		}
	}
	fmt.Fprintf(&b, "Unassigned worklogs: %d\n", report.Unassigned)
	return b.String()
}
