package cmd

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/spf13/cobra"

	"github.com/sandrolain/sdt/internal/searcheval"
)

func outputContextEval(cmd *cobra.Command, r contextEvalReport, noFiles bool) error {
	switch getFormat(cmd) {
	case fmtJSON:
		out, err := json.MarshalIndent(r, "", "  ")
		if err != nil {
			return err
		}
		outputBytes(cmd, append(out, '\n'))
	case fmtYAML:
		out, err := yaml.Marshal(r)
		if err != nil {
			return err
		}
		outputBytes(cmd, out)
	default:
		if noFiles {
			outputString(cmd, "no eval cases under context/evals/search\n")
			return nil
		}
		outputString(cmd, contextEvalText(r))
	}
	return nil
}

func contextEvalText(r contextEvalReport) string {
	var b strings.Builder
	row := func(mode, class string, s searcheval.Stats) {
		fmt.Fprintf(&b, "%-8s %-7s cases %d  hit@3 %.2f  MRR@10 %.3f  empty %d  median %.1f ms\n",
			mode, class, s.Cases, s.HitAt3, s.MRR10, s.Empty, s.MedianMS)
	}
	for _, m := range r.Modes {
		if !m.Measured {
			fmt.Fprintf(&b, "%s: not measured (%s)\n", m.Mode, m.Reason)
			continue
		}
		for _, class := range []string{searcheval.ClassCorpus, searcheval.ClassWiki} {
			if s, ok := m.ByClass[class]; ok {
				row(m.Mode, class, s)
			}
		}
		row(m.Mode, "total", m.Total)
	}
	for _, c := range r.Cases {
		if c.Rank > 0 && c.Rank <= 3 {
			continue
		}
		rank, first := "-", "-"
		if c.Rank > 0 {
			rank = strconv.Itoa(c.Rank)
		}
		if len(c.First) > 0 {
			first = strings.Join(c.First, ", ")
		}
		fmt.Fprintf(&b, "miss  %s  %s  rank %s  first %s\n", c.Mode, c.Name, rank, first)
	}
	for _, i := range r.Invalid {
		fmt.Fprintf(&b, "invalid  %s  missing %s\n", i.Name, strings.Join(i.Missing, ", "))
	}
	for _, f := range r.Failures {
		fmt.Fprintf(&b, "fail  %s\n", f)
	}
	if !r.FloorsChecked {
		b.WriteString("floors not checked (--all)\n")
	}
	return b.String()
}
