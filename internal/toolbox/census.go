package toolbox

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/sandrolain/sdt/internal/census"
	"github.com/sandrolain/sdt/internal/projectconfig"
	"github.com/spf13/cobra"
)

type censusShape struct {
	Name  string  `json:"name" yaml:"name"`
	Count int     `json:"count" yaml:"count"`
	Share float64 `json:"share" yaml:"share"`
}

type censusResult struct {
	Window      map[string]string `json:"window" yaml:"window"`
	Total       int               `json:"total" yaml:"total"`
	Unsupported int               `json:"unsupported,omitempty" yaml:"unsupported,omitempty"`
	Shapes      []censusShape     `json:"shapes" yaml:"shapes"`
}

//nolint:gocognit // Source parsing, project attribution, date filtering, and summary form one report pipeline.
func newCensusCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "census",
		Short: "Classify completed shell commands from agent transcripts",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path := getStringFlag(cmd, "file", false)
			input := cmd.InOrStdin()
			if path != "" && path != "-" {
				data, err := os.ReadFile(path) // #nosec G304 -- transcript file is explicitly named by the caller
				if err != nil {
					return err
				}
				input = bytes.NewReader(data)
			}
			root, err := projectconfig.ResolveRoot("")
			if err != nil {
				return err
			}
			lines := make([][]byte, 0, 256)
			scanner := bufio.NewScanner(input)
			scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
			for scanner.Scan() {
				if strings.TrimSpace(scanner.Text()) != "" {
					lines = append(lines, append([]byte(nil), scanner.Bytes()...))
				}
			}
			if err := scanner.Err(); err != nil {
				return err
			}
			workspace := map[string]string(nil)
			workspacePath := getStringFlag(cmd, "workspace", false)
			if workspacePath != "" {
				workspaceBytes, err := os.ReadFile(workspacePath) // #nosec G304 -- workspace metadata is explicitly named by the caller
				if err != nil {
					return err
				}
				workspace, err = census.WorkspaceRoots(workspaceBytes)
				if err != nil {
					return fmt.Errorf("%s: invalid workspace metadata: %w", workspacePath, err)
				}
			}
			records, unsupported, err := census.ParseJSONLWithWorkspace(lines, root, workspace)
			if err != nil {
				return err
			}
			since, until, err := censusWindowOf(cmd)
			if err != nil {
				return err
			}
			counts := make(map[string]int, len(census.Shapes))
			total := 0
			for _, record := range records {
				ts, err := time.Parse(time.RFC3339, strings.TrimSpace(record.Timestamp))
				if err != nil {
					return fmt.Errorf("%s record %q: timestamp is not RFC3339: %w", path, record.ToolID, err)
				}
				if !since.IsZero() && ts.Before(since) || !until.IsZero() && ts.After(until) {
					continue
				}
				counts[census.Classify(record.Command)]++
				total++
			}
			res := censusResult{Window: map[string]string{}, Total: total, Unsupported: unsupported}
			if value := strings.TrimSpace(getStringFlag(cmd, "since", false)); value != "" {
				res.Window["since"] = value
			}
			if value := strings.TrimSpace(getStringFlag(cmd, "until", false)); value != "" {
				res.Window["until"] = value
			}
			for _, name := range census.Shapes {
				count := counts[name]
				share := 0.0
				if total > 0 {
					share = float64(count) / float64(total) * 100
				}
				res.Shapes = append(res.Shapes, censusShape{Name: name, Count: count, Share: share})
			}
			sort.SliceStable(res.Shapes, func(i, j int) bool { return res.Shapes[i].Count > res.Shapes[j].Count })
			return outputCensus(cmd, res)
		},
	}
	cmd.Flags().StringP("file", "f", "-", "JSONL transcript extract (default: stdin; - for stdin)")
	cmd.Flags().String("since", "", "Include calls on/after this RFC3339 instant or date")
	cmd.Flags().String("until", "", "Include calls on/before this RFC3339 instant or date")
	cmd.Flags().String("workspace", "", "Copilot workspace.yaml metadata for project attribution")
	return cmd
}

func outputCensus(cmd *cobra.Command, res censusResult) error {
	switch getFormat(cmd) {
	case fmtJSON:
		out, err := json.MarshalIndent(res, "", "  ")
		if err != nil {
			return err
		}
		outputBytes(cmd, append(out, '\n'))
	case fmtYAML:
		out, err := yaml.Marshal(res)
		if err != nil {
			return err
		}
		outputBytes(cmd, out)
	default:
		var b strings.Builder
		fmt.Fprintf(&b, "%-22s %8s %8s\n", "shape", "count", "share")
		for _, row := range res.Shapes {
			fmt.Fprintf(&b, "%-22s %8d %7.1f%%\n", row.Name, row.Count, row.Share)
		}
		fmt.Fprintf(&b, "%-22s %8d\n", "total", res.Total)
		if res.Unsupported > 0 {
			fmt.Fprintf(&b, "%-22s %8d\n", "unsupported", res.Unsupported)
		}
		outputString(cmd, b.String())
	}
	return nil
}

func censusWindowOf(cmd *cobra.Command) (time.Time, time.Time, error) {
	parse := func(flag string, end bool) (time.Time, error) {
		raw := strings.TrimSpace(getStringFlag(cmd, flag, false))
		if raw == "" {
			return time.Time{}, nil
		}
		if value, err := time.Parse(time.RFC3339, raw); err == nil {
			return value, nil
		}
		value, err := time.Parse("2006-01-02", raw)
		if err != nil {
			return time.Time{}, fmt.Errorf("--%s wants RFC3339 or YYYY-MM-DD, got %q", flag, raw)
		}
		if end {
			value = value.Add(24*time.Hour - time.Nanosecond)
		}
		return value, nil
	}
	since, err := parse("since", false)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	until, err := parse("until", true)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	if !since.IsZero() && !until.IsZero() && until.Before(since) {
		return time.Time{}, time.Time{}, fmt.Errorf("--until precedes --since")
	}
	return since, until, nil
}
