package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/sandrolain/sdt/cli/utils/converter"
	"github.com/sandrolain/sdt/internal/doc2md"
	"github.com/sandrolain/sdt/internal/search"
	"github.com/spf13/cobra"
)

// doc2mdConvert and doc2mdTools are the exec seams; tests replace them so no
// real converter is required.
var (
	doc2mdConvert = doc2md.Convert
	doc2mdTools   = doc2md.Tools
)

var doc2mdCmd = &cobra.Command{
	Use:     "doc2md <file>...",
	Aliases: []string{"d2m"},
	Short:   "Convert documents to Markdown with the first runnable converter",
	Long: `Convert one or more local documents to GitHub-Flavored Markdown.

The converter chain is tried in order: anydoc, docling, markitdown. A tool
counts as available only when it launches (an exec probe, never a PATH lookup),
and a tool that fails, times out or produces no markdown advances the chain.

Markdown goes to stdout to read. --keep stores the document under
context/.refs/converted/<slug>-<sha256[:12]>.md with provenance frontmatter
and prints the path, then the routing counts the ingestion doctrine asks for —
section-level headings (markdown levels 2 and 3 of the conversion) and the
conversion's lines — so the receipt is measured here, never by hand;
--output-file writes the same stamped document to an
explicit path. A re-keep of an already kept source that would produce different
bytes is refused (the citing documents' digests are named), because that rewrite
is what makes refs/converted/<file>@<sha> citations stale; --force is the
explicit way through. Exit codes are normalized:
  0 success · 1 failed · 2 no runnable converter · 3 PDF needs OCR

This command replaces the removed context/scripts/convert-to-md.sh wrapper
(the old invocation was "context/scripts/convert-to-md.sh <file> [outdir]").`,
	Args: cobra.ArbitraryArgs,
	Run:  runDoc2md,
}

var doc2mdListCmd = &cobra.Command{
	Use:   useList,
	Short: "List the kept converted documents",
	Long: `List the kept converted corpus. The rows are read from the per-file
frontmatter under context/.refs/converted/ (never from index.md), so the
projection can never become a second source of truth. --format json|yaml
prints the machine view and adds each artifact's routing counts
(section_headings, lines) measured on the file, so older keeps can be
refilled from the listing alone.

Examples:
  sdt doc2md list
  sdt doc2md list --format json`,
	Args: cobra.NoArgs,
	Run:  runDoc2mdList,
}

var doc2mdSetCmd = &cobra.Command{
	Use:   "set <file>",
	Short: "Enrich a kept document's summary and links",
	Long: `Set the summary and links of a kept document and refresh both index
projections. <file> is the basename of a file under context/.refs/converted/
(or a path inside it). It is the only mutator of the kept corpus; a document
with no relation simply carries no links.

Examples:
  sdt doc2md set report-ab12cd34ef56.md --summary "Q3 financials"
  sdt doc2md set report-ab12cd34ef56.md --link analysis/<analysis-file>.md`,
	Args: cobra.ExactArgs(1),
	Run:  runDoc2mdSet,
}

var doc2mdReindexCmd = &cobra.Command{
	Use:   "reindex",
	Short: "Regenerate the converted-corpus index projections",
	Long: `Regenerate context/.refs/converted/index.md and index.json from the per-file
frontmatter. Neither file is written when unchanged.

Examples:
  sdt doc2md reindex`,
	Args: cobra.NoArgs,
	Run:  runDoc2mdReindex,
}

var doc2mdToolsCmd = &cobra.Command{
	Use:   "tools",
	Short: "Probe the converter chain and print which tools are runnable",
	Long: `Probe every converter in the chain (anydoc, docling, markitdown) and print
whether it launches, plus its version when it reports one.

A tool is available only if it launches; presence on PATH is not enough.`,
	Args: cobra.NoArgs,
	Run:  runDoc2mdTools,
}

func runDoc2md(cmd *cobra.Command, args []string) {
	timeout, err := cmd.Flags().GetDuration("timeout")
	exitWithError(cmd, err)
	force := getBoolFlag(cmd, "force", false)
	tool := getStringFlag(cmd, "tool", false)
	keep := getBoolFlag(cmd, "keep", false)
	dir := getStringFlag(cmd, "dir", false)
	glob := getStringFlag(cmd, "glob", false)
	name := getStringFlag(cmd, "name", false)
	outputFile := getStringFlag(cmd, "output-file", false)
	if keep && outputFile != "" {
		exitWithError(cmd, fmt.Errorf("cannot use both --keep and --output-file"))
		return
	}
	if dir != "" && outputFile != "" {
		exitWithError(cmd, fmt.Errorf("--dir cannot be combined with --output-file; use --keep or JSON/YAML"))
		return
	}
	if glob != "" && dir == "" {
		exitWithError(cmd, fmt.Errorf("--glob filters --dir; name the directory"))
		return
	}
	inputs, err := doc2mdInputs(args, dir, keep, getFormat(cmd), glob)
	if err != nil {
		exitWithError(cmd, err)
		return
	}

	results := make([]doc2md.Result, 0, len(inputs))
	for _, input := range inputs {
		results = append(results, runDoc2mdOne(input, timeout, tool, keep, outputFile, name, force))
	}
	outputDoc2md(cmd, dir, inputs, results, keep, outputFile)
	exitWithDoc2mdStatus(results)
}

// doc2mdInputs expands --dir and enforces the batch guard: a text run without
// --keep would concatenate unrelated markdown on stdout.
func doc2mdInputs(args []string, dir string, keep bool, format, glob string) ([]string, error) {
	if dir == "" && len(args) == 0 {
		return nil, fmt.Errorf("name a file or use --dir")
	}
	if dir == "" {
		return args, nil
	}
	if !keep && format == formatText {
		return nil, fmt.Errorf("--dir needs --keep or --format json|yaml; a text run would concatenate markdown")
	}
	files, skipped, err := doc2mdDirInputs(dir, glob)
	if err != nil {
		return nil, err
	}
	if skipped > 0 {
		slog.Info("documents skipped by --glob", "count", skipped)
	}
	return append(args, files...), nil
}

func runDoc2mdOne(input string, timeout time.Duration, tool string, keep bool, outputFile, name string, force bool) doc2md.Result {
	if converter.DocumentExtension(input) == "" {
		return doc2md.Result{
			Status: doc2md.StatusFailed,
			Reason: fmt.Sprintf("unsupported input %q (supported: %s)", input, strings.Join(converter.DocumentExtensions, " ")),
		}
	}
	res := doc2mdConvert(context.Background(), doc2md.Options{
		Input:   input,
		Timeout: timeout,
		Tool:    tool,
	})
	if res.Status == doc2md.StatusSuccess {
		// The routing counts ride on every success result, so a receipt is
		// never assembled by hand; MeasureArtifact re-derives them for
		// artifacts kept before this field existed.
		res.SectionHeadings, res.Lines = doc2md.Measure(res.Markdown)
	}
	if res.Status == doc2md.StatusSuccess && (keep || outputFile != "") {
		path, err := writeDoc2mdFile(input, res, keep, outputFile, name, force)
		if err != nil {
			res.Status = doc2md.StatusFailed
			res.Reason = err.Error()
		} else {
			res.KeptFile = path
			res.Markdown = ""
		}
	}
	return res
}

func outputDoc2md(cmd *cobra.Command, dir string, inputs []string, results []doc2md.Result, keep bool, outputFile string) {
	switch getFormat(cmd) {
	case fmtJSON:
		payload := any(results)
		if dir != "" {
			payload = doc2mdBatchEntries(inputs, results)
		}
		data, err := json.MarshalIndent(payload, "", "  ")
		exitWithError(cmd, err)
		outputString(cmd, string(data)+"\n")
	case fmtYAML:
		payload := any(results)
		if dir != "" {
			payload = doc2mdBatchEntries(inputs, results)
		}
		data, err := yaml.Marshal(payload)
		exitWithError(cmd, err)
		outputBytes(cmd, data)
	default:
		if dir != "" {
			outputDoc2mdBatch(cmd, inputs, results)
			return
		}
		outputDoc2mdSingle(cmd, results, keep, outputFile)
	}
}

func outputDoc2mdBatch(cmd *cobra.Command, inputs []string, results []doc2md.Result) {
	for i, r := range results {
		status := string(r.Status)
		if r.Status == doc2md.StatusSuccess {
			status = "ok"
		}
		line := fmt.Sprintf("%s\t%s", status, inputs[i])
		if r.KeptFile != "" {
			line += "\t" + r.KeptFile
		}
		if r.Reason != "" {
			line += "\t" + r.Reason
		}
		outputString(cmd, line+"\n")
	}
}

func outputDoc2mdSingle(cmd *cobra.Command, results []doc2md.Result, keep bool, outputFile string) {
	for _, r := range results {
		if r.Status != doc2md.StatusSuccess {
			continue
		}
		switch {
		case keep && r.KeptFile != "":
			outputString(cmd, r.KeptFile+"\n")
			outputString(cmd, fmt.Sprintf("%d section-level headings, %d lines\n", r.SectionHeadings, r.Lines))
		case outputFile != "":
			// crawldown's --output-file is silent on stdout.
		default:
			markdown := r.Markdown
			if !strings.HasSuffix(markdown, "\n") {
				markdown += "\n"
			}
			outputString(cmd, markdown)
		}
	}
}

// writeDoc2mdFile keeps the conversion under the converted-source directory or writes
// it to the explicit --output-file path, always with the provenance frontmatter.
func writeDoc2mdFile(input string, res doc2md.Result, keep bool, outputFile, name string, force bool) (string, error) {
	doc := doc2md.Document{Source: input, Name: name, Converter: res.Converter, Markdown: res.Markdown, Force: force}
	if keep {
		dir, root, err := doc2mdKeepDir()
		if err != nil {
			return "", err
		}
		if err := doc2mdSourceInsideRoot(root, input); err != nil {
			return "", err
		}
		path, created, err := doc2md.Keep(doc, dir)
		if err != nil {
			return "", err
		}
		if created {
			if _, _, err := doc2md.Reindex(dir); err != nil {
				return "", err
			}
		}
		if rel, relErr := filepath.Rel(root, path); relErr == nil {
			return filepath.ToSlash(rel), nil
		}
		return path, nil
	}
	body, err := doc2md.Render(doc)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(outputFile, body, 0o600); err != nil {
		return "", fmt.Errorf("write %s: %w", outputFile, err)
	}
	return outputFile, nil
}

// doc2mdKeepDir resolves --keep's destination against the project root — the
// directory that owns .sdt.yaml — never against the working directory. A
// relative destination is how an artifact once landed inside the immutable
// ingestion tree when the command ran from a subdirectory: the printed path was
// project-relative and the write was not.
func doc2mdKeepDir() (dir, root string, err error) {
	root = sdtProjectRoot()
	if root == "" {
		return "", "", fmt.Errorf("--keep writes into a project's %s; no %s found above the working directory", sdtConvertedDir, sdtConfigFile)
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", "", fmt.Errorf("resolve project root %s: %w", root, err)
	}
	return filepath.Join(abs, sdtConvertedDir), abs, nil
}

// doc2mdSourceInsideRoot refuses a kept source outside the project: its
// provenance would name a path the corpus cannot resolve.
func doc2mdSourceInsideRoot(root, input string) error {
	abs, err := filepath.Abs(input)
	if err != nil {
		return fmt.Errorf("resolve source %s: %w", input, err)
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return fmt.Errorf("--keep refuses a source outside the project root %s: %s", root, input)
	}
	return nil
}

type doc2mdBatchEntry struct {
	Input string `json:"input" yaml:"input"`
	doc2md.Result
}

func doc2mdBatchEntries(inputs []string, results []doc2md.Result) []doc2mdBatchEntry {
	out := make([]doc2mdBatchEntry, 0, len(results))
	for i, r := range results {
		input := ""
		if i < len(inputs) {
			input = inputs[i]
		}
		if r.Status == doc2md.StatusSuccess {
			r.Status = doc2md.Status("ok")
		}
		out = append(out, doc2mdBatchEntry{Input: input, Result: r})
	}
	return out
}

func doc2mdDirInputs(dir, glob string) (files []string, skipped int, err error) {
	match, err := search.GlobMatcher(glob)
	if err != nil {
		return nil, 0, fmt.Errorf("--glob: %w", err)
	}
	err = filepath.WalkDir(dir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") || converter.DocumentExtension(d.Name()) == "" {
			return nil
		}
		rel, relErr := filepath.Rel(dir, path)
		if relErr != nil || !match(filepath.ToSlash(rel)) {
			skipped++
			return nil
		}
		files = append(files, path)
		return nil
	})
	return files, skipped, err
}

func exitWithDoc2mdStatus(results []doc2md.Result) {
	code := 0
	for _, r := range results {
		if r.Status == doc2md.StatusSuccess {
			continue
		}
		if c := r.Status.ExitCode(); c > code {
			code = c
		}
		slog.Error("conversion failed", "status", string(r.Status), "reason", r.Reason)
	}
	if code != 0 {
		exit(code)
	}
}

func runDoc2mdList(cmd *cobra.Command, _ []string) {
	idx, err := doc2md.ReadIndex(sdtConvertedDir)
	if err != nil {
		exitWithError(cmd, err)
		return
	}
	switch getFormat(cmd) {
	case fmtJSON:
		counted := make([]doc2md.CountedEntry, 0, len(idx.Documents))
		for _, entry := range idx.Documents {
			counted = append(counted, doc2md.NewCountedEntry(sdtConvertedDir, entry))
		}
		data, err := json.MarshalIndent(counted, "", "  ")
		exitWithError(cmd, err)
		outputString(cmd, string(data)+"\n")
	case fmtYAML:
		data, err := yaml.Marshal(idx.Documents)
		exitWithError(cmd, err)
		outputBytes(cmd, data)
	default:
		if len(idx.Documents) == 0 {
			return
		}
		for _, e := range idx.Documents {
			line := e.File
			if e.Summary != "" {
				line += "\t" + e.Summary
			}
			if len(e.Links) > 0 {
				line += "\t" + strings.Join(e.Links, ",")
			}
			outputString(cmd, line+"\n")
		}
	}
}

func runDoc2mdSet(cmd *cobra.Command, args []string) {
	file := args[0]
	if strings.ContainsRune(file, os.PathSeparator) {
		file = filepathBase(file)
	}
	summary := getStringFlag(cmd, "summary", false)
	links := getStringArrayFlag(cmd, "link", false)
	force := getBoolFlag(cmd, "force", false)
	if summary == "" && len(links) == 0 {
		exitWithError(cmd, fmt.Errorf("nothing to set (pass --summary and/or --link)"))
		return
	}
	if err := doc2md.SetMetadata(sdtConvertedDir, file, summary, links, force); err != nil {
		exitWithError(cmd, err)
		return
	}
	outputString(cmd, file+"\n")
}

func runDoc2mdReindex(cmd *cobra.Command, _ []string) {
	wroteMD, wroteJSON, err := doc2md.Reindex(sdtConvertedDir)
	exitWithError(cmd, err)
	switch getFormat(cmd) {
	case fmtJSON:
		out, err := json.MarshalIndent(struct {
			Markdown bool `json:"markdown"`
			JSON     bool `json:"json"`
		}{wroteMD, wroteJSON}, "", "  ")
		exitWithError(cmd, err)
		outputString(cmd, string(out)+"\n")
	default:
		outputString(cmd, fmt.Sprintf("index.md %s; index.json %s\n", changed(wroteMD), changed(wroteJSON)))
	}
}

func changed(wrote bool) string {
	if wrote {
		return "written"
	}
	return "unchanged"
}

func filepathBase(p string) string {
	if i := strings.LastIndexByte(p, os.PathSeparator); i >= 0 {
		return p[i+1:]
	}
	return p
}

func runDoc2mdTools(cmd *cobra.Command, _ []string) {
	timeout, err := cmd.Flags().GetDuration("timeout")
	exitWithError(cmd, err)
	statuses := doc2mdTools(context.Background(), timeout)

	switch getFormat(cmd) {
	case fmtJSON:
		data, err := json.MarshalIndent(statuses, "", "  ")
		exitWithError(cmd, err)
		outputString(cmd, string(data)+"\n")
	case fmtYAML:
		data, err := yaml.Marshal(statuses)
		exitWithError(cmd, err)
		outputBytes(cmd, data)
	default:
		for _, s := range statuses {
			state := "unavailable"
			if s.Available {
				state = "available"
			}
			line := fmt.Sprintf("%-11s %-11s", s.Name, state)
			switch {
			case s.Version != "":
				line += " " + s.Version
			case s.Reason != "":
				line += " " + s.Reason
			}
			outputString(cmd, line+"\n")
		}
	}
}

func init() {
	doc2mdCmd.Flags().Bool("force", false, "Allow a rewrite of an existing kept artifact whose bytes would change (the citing documents are named either way)")
	doc2mdSetCmd.Flags().Bool("force", false, "Allow a byte-changing frontmatter rewrite of a cited artifact (the citing documents are named either way)")
	doc2mdCmd.Flags().String("tool", "", "Pin one converter (anydoc, docling, markitdown)")
	doc2mdCmd.Flags().Bool("keep", false, "Keep the document under context/.refs/converted/ with provenance frontmatter")
	doc2mdCmd.Flags().String("glob", "", "With --dir, convert only the documents matching this glob (the sdt find dialect)")
	doc2mdCmd.Flags().String("name", "", "Override the kept filename stem (with --keep)")
	doc2mdCmd.Flags().String("output-file", "", "Write the document to an explicit path instead of stdout")
	doc2mdCmd.Flags().String("dir", "", "Convert every supported document under this directory")
	doc2mdSetCmd.Flags().String("summary", "", "Document summary")
	doc2mdSetCmd.Flags().StringArray("link", nil, "Related document path (repeatable)")
	doc2mdCmd.PersistentFlags().Duration("timeout", doc2md.DefaultTimeout, "Per-process timeout")
	doc2mdCmd.AddCommand(doc2mdListCmd, doc2mdSetCmd, doc2mdReindexCmd, doc2mdToolsCmd)
	rootCmd.AddCommand(doc2mdCmd)
}
