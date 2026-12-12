package webcli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/sandrolain/sdt/internal/webcapture"
	"github.com/spf13/cobra"
)

type captureOutput struct {
	SchemaVersion int             `json:"schema_version" yaml:"schema_version"`
	Captures      []captureRecord `json:"captures" yaml:"captures"`
}

type captureRecord struct {
	URL      string `json:"url" yaml:"url"`
	Title    string `json:"title,omitempty" yaml:"title,omitempty"`
	SavedAt  string `json:"saved_at,omitempty" yaml:"saved_at,omitempty"`
	Path     string `json:"path,omitempty" yaml:"path,omitempty"`
	Markdown string `json:"markdown,omitempty" yaml:"markdown,omitempty"`
	Error    string `json:"error,omitempty" yaml:"error,omitempty"`
}

type partialError struct{ err error }

var capturePage = webcapture.CaptureSingle

func (e partialError) Error() string { return e.err.Error() }
func (e partialError) Unwrap() error { return e.err }

func newCrawldownCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "crawldown [url...]",
		Short: "Capture web pages as Markdown",
		RunE:  runCrawldown,
	}
	cmd.Flags().String("urls-file", "", "Read one URL per line from a file, or - for standard input")
	cmd.Flags().String("output-file", "", "Write one capture to this file")
	cmd.Flags().String("output", "", "Write captures to this directory")
	cmd.Flags().Int("timeout", 0, "Request timeout in seconds (default 30)")
	cmd.Flags().Int("max-document-bytes", 0, "Maximum attachment size in bytes")
	return cmd
}

func runCrawldown(cmd *cobra.Command, args []string) error {
	format, err := outputFormat(cmd)
	if err != nil {
		return err
	}
	inputFile, err := cmd.Flags().GetString("urls-file")
	if err != nil {
		return err
	}
	urls, err := readURLs(cmd, args, inputFile)
	if err != nil {
		return err
	}
	if len(urls) == 0 {
		return errors.New("no URLs supplied")
	}
	outFile, err := cmd.Flags().GetString("output-file")
	if err != nil {
		return err
	}
	outDir, err := cmd.Flags().GetString("output")
	if err != nil {
		return err
	}
	if outFile != "" && outDir != "" {
		return errors.New("cannot use both --output and --output-file")
	}
	if outFile != "" && len(urls) != 1 {
		return errors.New("--output-file requires exactly one URL")
	}
	path, err := configPath(cmd)
	if err != nil {
		return err
	}
	cfg, err := loadConfig(path)
	if err != nil {
		return err
	}
	timeout, err := resolvedInt(cmd, "timeout", "SDTWEB_TIMEOUT_SECONDS", cfg.TimeoutSeconds, 30)
	if err != nil {
		return err
	}
	if timeout <= 0 {
		return errors.New("timeout must be positive")
	}
	maxBytes, err := cmd.Flags().GetInt("max-document-bytes")
	if err != nil {
		return err
	}
	if outDir != "" {
		if err := os.MkdirAll(outDir, 0o700); err != nil {
			return fmt.Errorf("create output directory: %w", err)
		}
	}
	records, successes, failures := captureURLs(cmd, urls, outFile, outDir, timeout, maxBytes)
	if format == "text" {
		if err := renderCaptureText(cmd, records, outFile == "" && outDir == ""); err != nil {
			return err
		}
	} else if err := writeCaptureOutput(cmd, format, captureOutput{SchemaVersion: schemaVersion, Captures: records}); err != nil {
		return err
	}
	if successes == 0 {
		return errors.New("all URL captures failed")
	}
	if failures > 0 {
		return partialError{err: fmt.Errorf("%d capture(s) succeeded; %d failed", successes, failures)}
	}
	return nil
}

func captureURLs(cmd *cobra.Command, urls []string, outFile, outDir string, timeout, maxBytes int) ([]captureRecord, int, int) {
	records := make([]captureRecord, 0, len(urls))
	successes, failures := 0, 0
	for i, rawURL := range urls {
		if reporter := commandProgress(cmd); reporter != nil {
			reporter.Progress("capture", i+1, len(urls))
		}
		record, ok := captureOne(cmd, rawURL, i, outFile, outDir, timeout, maxBytes)
		records = append(records, record)
		if ok {
			successes++
		} else {
			failures++
		}
	}
	return records, successes, failures
}

func captureOne(cmd *cobra.Command, rawURL string, index int, outFile, outDir string, timeout, maxBytes int) (captureRecord, bool) {
	record := captureRecord{URL: rawURL}
	result, err := capturePage(cmd.Context(), webcapture.Options{URL: rawURL, PublicWeb: true, TimeoutSeconds: timeout, MaxDocumentBytes: maxBytes})
	if err != nil {
		record.Error = "capture failed"
		return record, false
	}
	record.Title, record.SavedAt = result.Page.Title, result.SavedAt
	if outFile != "" {
		return writeCaptureFile(record, outFile, result.Markdown)
	}
	if outDir != "" {
		path := filepath.Join(outDir, captureFilename(rawURL, index))
		return writeCaptureFile(record, path, result.Markdown)
	}
	record.Markdown = result.Markdown
	return record, true
}

func writeCaptureFile(record captureRecord, path, markdown string) (captureRecord, bool) {
	if err := os.WriteFile(path, []byte(markdown), 0o600); err != nil {
		record.Error = fmt.Sprintf("write output: %v", err)
		return record, false
	}
	record.Path = path
	return record, true
}

func renderCaptureText(cmd *cobra.Command, records []captureRecord, markdownToStdout bool) error {
	printedMarkdown := false
	for i, record := range records {
		if record.Error != "" {
			if _, err := fmt.Fprintf(cmd.ErrOrStderr(), "failed capture %d: %s\n", i+1, record.Error); err != nil {
				return err
			}
			continue
		}
		if markdownToStdout {
			if printedMarkdown {
				if _, err := fmt.Fprint(cmd.OutOrStdout(), "\n---\n\n"); err != nil {
					return err
				}
			}
			if _, err := fmt.Fprintln(cmd.OutOrStdout(), record.Markdown); err != nil {
				return err
			}
			printedMarkdown = true
		} else if record.Path != "" {
			if _, err := fmt.Fprintln(cmd.ErrOrStderr(), record.Path); err != nil {
				return err
			}
		}
	}
	return nil
}

func readURLs(cmd *cobra.Command, positional []string, inputFile string) ([]string, error) {
	if inputFile == "" {
		return positional, nil
	}
	if len(positional) > 0 {
		return nil, errors.New("use positional URLs or --urls-file, not both")
	}
	var reader *os.File
	if inputFile == "-" {
		return scanURLs(cmd.InOrStdin())
	}
	// #nosec G304 -- path is supplied explicitly by the local CLI user.
	f, err := os.Open(inputFile)
	if err != nil {
		return nil, fmt.Errorf("open URL list: %w", err)
	}
	reader = f
	urls, scanErr := scanURLs(reader)
	closeErr := reader.Close()
	if scanErr != nil {
		return nil, scanErr
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close URL list: %w", closeErr)
	}
	return urls, nil
}

func scanURLs(reader interface{ Read([]byte) (int, error) }) ([]string, error) {
	scanner := bufio.NewScanner(reader)
	urls := make([]string, 0)
	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if _, err := url.ParseRequestURI(line); err != nil {
			return nil, fmt.Errorf("invalid URL list entry on line %d", lineNumber)
		}
		urls = append(urls, line)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read URL list: %w", err)
	}
	return urls, nil
}

func captureFilename(raw string, index int) string {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Sprintf("%03d-page.md", index+1)
	}
	name := filepath.Base(u.Path)
	if name == "." || name == "/" || name == "" {
		name = u.Hostname()
	}
	name = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
			return r
		}
		return '-'
	}, name)
	if name == "" || name == "." || name == ".." {
		name = "page"
	}
	return fmt.Sprintf("%03d-%s.md", index+1, name)
}

func writeCaptureOutput(cmd *cobra.Command, format string, payload captureOutput) error {
	if format == formatJSON {
		enc := json.NewEncoder(cmd.OutOrStdout())
		enc.SetIndent("", "  ")
		return enc.Encode(payload)
	}
	data, err := yaml.Marshal(payload)
	if err == nil {
		_, err = cmd.OutOrStdout().Write(data)
	}
	return err
}
