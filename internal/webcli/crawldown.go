package webcli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/sandrolain/sdt/cli/utils/converter"
	"github.com/sandrolain/sdt/cli/utils/crawler"
	"github.com/sandrolain/sdt/internal/webcapture"
	"github.com/spf13/cobra"
)

type captureOutput struct {
	SchemaVersion int             `json:"schema_version" yaml:"schema_version"`
	Captures      []captureRecord `json:"captures" yaml:"captures"`
}

type captureRecord struct {
	URL           string            `json:"url" yaml:"url"`
	Title         string            `json:"title,omitempty" yaml:"title,omitempty"`
	SavedAt       string            `json:"saved_at,omitempty" yaml:"saved_at,omitempty"`
	Kind          string            `json:"kind,omitempty" yaml:"kind,omitempty"`
	Path          string            `json:"path,omitempty" yaml:"path,omitempty"`
	Markdown      string            `json:"markdown,omitempty" yaml:"markdown,omitempty"`
	Error         string            `json:"error,omitempty" yaml:"error,omitempty"`
	Documents     []captureDocument `json:"documents,omitempty" yaml:"documents,omitempty"`
	rawDocuments  []crawler.Document
	refused       int64
	captureErrors int64
}

type captureDocument struct {
	URL  string `json:"url" yaml:"url"`
	Path string `json:"path" yaml:"path"`
}

type captureFrontmatter struct {
	URL         string `yaml:"url"`
	Title       string `yaml:"title"`
	SavedAt     string `yaml:"saved_at"`
	Date        string `yaml:"date,omitempty"`
	Description string `yaml:"description,omitempty"`
	Keywords    string `yaml:"keywords,omitempty"`
	Author      string `yaml:"author,omitempty"`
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
	cmd.Flags().Int("concurrency", 4, "Maximum simultaneous URL captures (1-32)")
	cmd.Flags().IntP("depth", "d", 2, "Maximum crawl depth")
	cmd.Flags().StringArrayP("exclude", "e", nil, "URL path prefixes to exclude (repeatable)")
	cmd.Flags().StringArray("allowed-path", nil, "Only crawl URLs whose path starts with this prefix (repeatable)")
	cmd.Flags().StringArray("allowed-path-regex", nil, "Only crawl URLs whose path matches this regex (repeatable)")
	cmd.Flags().Int("delay", 0, "Delay in seconds between requests")
	cmd.Flags().String("user-agent", "sdt/1.0", "HTTP user agent for requests")
	cmd.Flags().Bool("ignore-robots-txt", false, "Ignore robots.txt restrictions")
	cmd.Flags().Bool("sitemap", false, "Seed recursive crawl from site sitemaps")
	cmd.Flags().Bool("follow-external", false, "Follow links to external domains")
	cmd.Flags().Bool("download-docs", false, "Also download linked documents")
	cmd.Flags().Int("limit", 0, "Maximum number of pages in a crawl (0 = unlimited)")
	cmd.Flags().Bool("no-frontmatter", false, "Omit YAML frontmatter")
	cmd.Flags().Bool("no-title", false, "Do not inject the page title as an H1")
	cmd.Flags().Bool("allow-private-network", false, "Allow HTTP(S) requests to private, loopback and link-local addresses")
	cmd.Flags().Bool("javascript", false, "Render pages with JavaScript using headless Chrome")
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
	if err := validateCaptureOutput(outFile, outDir, len(urls)); err != nil {
		return err
	}
	downloadDocs := ignoredFlagError(cmd.Flags().GetBool("download-docs"))
	javascript := ignoredFlagError(cmd.Flags().GetBool("javascript"))
	if downloadDocs && outDir == "" {
		return errors.New("--download-docs requires --output")
	}
	fromList := inputFile != ""
	if outDir != "" && len(urls) == 1 && !fromList {
		if javascript {
			return errors.New("--javascript is available for single-page and batch capture, not recursive crawl")
		}
		return runRecursiveCrawl(cmd, urls[0], outDir)
	}
	if hasRecursiveOptions(cmd) {
		return errors.New("recursive crawl options require one URL and --output")
	}
	timeout, err := captureTimeout(cmd)
	if err != nil {
		return err
	}
	maxBytes, err := cmd.Flags().GetInt("max-document-bytes")
	if err != nil {
		return err
	}
	concurrency, err := cmd.Flags().GetInt("concurrency")
	if err != nil {
		return err
	}
	if concurrency < 1 || concurrency > 32 {
		return errors.New("concurrency must be between 1 and 32")
	}
	if maxBytes < 0 {
		return errors.New("max-document-bytes must be positive")
	}
	if maxBytes == 0 {
		maxBytes = 100 << 20
	}
	noFrontmatter := ignoredFlagError(cmd.Flags().GetBool("no-frontmatter"))
	noTitle := ignoredFlagError(cmd.Flags().GetBool("no-title"))
	userAgent := ignoredFlagError(cmd.Flags().GetString("user-agent"))
	allowPrivate := ignoredFlagError(cmd.Flags().GetBool("allow-private-network"))
	if javascript && downloadDocs {
		return errors.New("--javascript cannot be combined with --download-docs")
	}
	var renderer *webcapture.Renderer
	if javascript {
		renderer, err = webcapture.NewRenderer(cmd.Context(), allowPrivate, time.Duration(timeout)*time.Second)
		if err != nil {
			return err
		}
		defer renderer.Close()
	}
	if outDir != "" {
		if err := os.MkdirAll(outDir, 0o700); err != nil {
			return fmt.Errorf("create output directory: %w", err)
		}
	}
	records, successes, failures := captureURLs(cmd, urls, outFile, outDir, timeout, maxBytes, concurrency, downloadDocs, noFrontmatter, noTitle, userAgent, allowPrivate, renderer)
	return finishCaptures(cmd, format, records, outFile, outDir, successes, failures)
}

func hasRecursiveOptions(cmd *cobra.Command) bool {
	return cmd.Flags().Changed("depth") || cmd.Flags().Changed("exclude") || cmd.Flags().Changed("allowed-path") || cmd.Flags().Changed("allowed-path-regex") || cmd.Flags().Changed("sitemap") || cmd.Flags().Changed("follow-external") || cmd.Flags().Changed("ignore-robots-txt") || cmd.Flags().Changed("limit")
}

func captureTimeout(cmd *cobra.Command) (int, error) {
	path, err := configPath(cmd)
	if err != nil {
		return 0, err
	}
	cfg, err := loadConfig(path)
	if err != nil {
		return 0, err
	}
	timeout, err := resolvedInt(cmd, "timeout", "SDTWEB_TIMEOUT_SECONDS", cfg.TimeoutSeconds, 30)
	if err != nil {
		return 0, err
	}
	if timeout <= 0 {
		return 0, errors.New("timeout must be positive")
	}
	return timeout, nil
}

func finishCaptures(cmd *cobra.Command, format string, records []captureRecord, outFile, outDir string, successes, failures int) error {
	if format == textFormat {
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

func validateCaptureOutput(outFile, outDir string, urlCount int) error {
	if outFile != "" && outDir != "" {
		return errors.New("cannot use both --output and --output-file")
	}
	if outFile != "" && urlCount != 1 {
		return errors.New("--output-file requires exactly one URL")
	}
	return nil
}

type captureResult struct {
	record captureRecord
	ok     bool
}

// savePages writes every page before any document, so that a server-named
// document cannot take the name of a page from the same run.
func savePages(results []captureResult, urls []string, outFile string, directory *outputDirectory) {
	for index := range results {
		if results[index].ok {
			results[index].record, results[index].ok = savePage(results[index].record, urls[index], index, outFile, directory)
		}
	}
}

func captureURLs(cmd *cobra.Command, urls []string, outFile, outDir string, timeout, maxBytes, concurrency int, downloadDocs, noFrontmatter, noTitle bool, userAgent string, allowPrivate bool, renderer *webcapture.Renderer) ([]captureRecord, int, int) {
	results := make([]captureResult, len(urls))
	delay := ignoredFlagError(cmd.Flags().GetInt("delay"))
	interval := 200 * time.Millisecond
	if delay > 0 {
		interval = time.Duration(delay) * time.Second
	}
	pacer := webcapture.NewHostPacer(interval)
	jobs := make(chan int)
	var workers sync.WaitGroup
	for worker := 0; worker < min(concurrency, len(urls)); worker++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for index := range jobs {
				record, ok := captureOneWithOptions(cmd, urls[index], timeout, maxBytes, pacer, downloadDocs, noFrontmatter, noTitle, userAgent, allowPrivate, renderer)
				results[index] = captureResult{record: record, ok: ok}
			}
		}()
	}

	for index := range urls {
		select {
		case jobs <- index:
		case <-cmd.Context().Done():
			for remaining := index; remaining < len(urls); remaining++ {
				results[remaining] = captureResult{record: captureRecord{URL: urls[remaining], Error: "capture failed"}}
			}
			index = len(urls)
		}
		if index == len(urls) {
			break
		}
	}
	close(jobs)
	workers.Wait()

	directory := newOutputDirectory(outDir)
	if outFile != "" || outDir != "" {
		savePages(results, urls, outFile, directory)
	}

	records := make([]captureRecord, len(urls))
	successes, failures := 0, 0
	for index, result := range results {
		record := result.record
		if result.ok && outDir != "" {
			record, result.ok = saveDocuments(record, directory)
		}
		if result.ok && (record.refused > 0 || record.captureErrors > 0) {
			result.ok = false
			record.Error = "capture completed with errors"
		}
		if reporter := commandProgress(cmd); reporter != nil {
			reporter.Progress("capture", index+1, len(urls))
		}
		records[index] = record
		if result.ok {
			successes++
		} else {
			failures++
		}
	}
	return records, successes, failures
}

func savePage(record captureRecord, rawURL string, index int, outFile string, directory *outputDirectory) (captureRecord, bool) {
	var ok bool
	if directory.path == "" {
		record, ok = writeCaptureFile(record, outFile, record.Markdown)
	} else {
		path := filepath.Join(directory.path, directory.reservePage(captureFilename(rawURL, index)))
		if err := replaceFile(path, []byte(record.Markdown)); err != nil {
			record.Error = fmt.Sprintf("write output: %v", err)
		} else {
			record.Path, ok = path, true
		}
	}
	record.Markdown = ""
	return record, ok
}

func saveDocuments(record captureRecord, directory *outputDirectory) (captureRecord, bool) {
	for _, doc := range record.rawDocuments {
		path, err := directory.writeDocument(documentName(doc), doc.Body)
		if err != nil {
			record.Error = "document write failed"
			return record, false
		}
		record.Documents = append(record.Documents, captureDocument{URL: doc.URL, Path: path})
	}
	return record, true
}

func documentName(doc crawler.Document) string {
	if name := converter.FilenameFromDisposition(doc.Disposition); name != "" {
		return name
	}
	return converter.GenerateAssetFilename(doc.URL)
}

func captureOneWithOptions(cmd *cobra.Command, rawURL string, timeout, maxBytes int, pacer *webcapture.HostPacer, downloadDocs, noFrontmatter, noTitle bool, userAgent string, allowPrivate bool, renderer *webcapture.Renderer) (captureRecord, bool) {
	record := captureRecord{URL: rawURL}
	result, err := capturePage(cmd.Context(), webcapture.Options{URL: rawURL, PublicWeb: true, TimeoutSeconds: timeout, MaxDocumentBytes: maxBytes, HostPacer: pacer, DownloadDocuments: downloadDocs, NoFrontmatter: noFrontmatter, NoTitle: noTitle, UserAgent: userAgent, AllowPrivateNetwork: allowPrivate, Renderer: renderer})
	if err != nil {
		record.Error = "capture failed"
		return record, false
	}
	record.Title, record.SavedAt = result.Page.Title, result.SavedAt
	record.Markdown = result.Markdown
	record.rawDocuments = result.Documents
	record.refused = result.Refused
	record.captureErrors = result.Errors
	return record, true
}

type recursiveEntry struct {
	record   captureRecord
	markdown string
	name     string
	body     []byte
	document bool
}

func recursivePageHandler(conv *converter.Converter, noTitle, noFrontmatter bool, mu *sync.Mutex, entries map[string]recursiveEntry) func(crawler.Page) {
	return func(page crawler.Page) {
		markdown, convertErr := conv.Convert(page.Content)
		if convertErr != nil {
			return
		}
		if !noTitle && page.Title != "" && !strings.HasPrefix(strings.TrimSpace(markdown), "# ") {
			markdown = fmt.Sprintf("# %s\n\n%s", page.Title, markdown)
		}
		saved := time.Now().UTC().Format(time.RFC3339)
		if !noFrontmatter {
			frontmatter, marshalErr := yaml.Marshal(captureFrontmatter{URL: page.URL, Title: page.Title, SavedAt: saved, Date: page.Date, Description: page.Description, Keywords: page.Keywords, Author: page.Author})
			if marshalErr != nil {
				return
			}
			markdown = "---\n" + string(frontmatter) + "---\n\n" + markdown
		}
		mu.Lock()
		entries[page.URL] = recursiveEntry{record: captureRecord{URL: page.URL, Title: page.Title, SavedAt: saved, Kind: "page"}, markdown: markdown}
		mu.Unlock()
	}
}

func runRecursiveCrawl(cmd *cobra.Command, targetURL, outputDir string) error {
	format, err := outputFormat(cmd)
	if err != nil {
		return err
	}
	configFile, err := configPath(cmd)
	if err != nil {
		return err
	}
	cfg, err := loadConfig(configFile)
	if err != nil {
		return err
	}
	timeout, err := resolvedInt(cmd, "timeout", "SDTWEB_TIMEOUT_SECONDS", cfg.TimeoutSeconds, 60)
	if err != nil {
		return err
	}
	if timeout <= 0 {
		return errors.New("timeout must be positive")
	}
	depth := ignoredFlagError(cmd.Flags().GetInt("depth"))
	delay := ignoredFlagError(cmd.Flags().GetInt("delay"))
	limit := ignoredFlagError(cmd.Flags().GetInt("limit"))
	maxBytes := ignoredFlagError(cmd.Flags().GetInt("max-document-bytes"))
	userAgent := ignoredFlagError(cmd.Flags().GetString("user-agent"))
	ignoreRobots := ignoredFlagError(cmd.Flags().GetBool("ignore-robots-txt"))
	sitemap := ignoredFlagError(cmd.Flags().GetBool("sitemap"))
	followExternal := ignoredFlagError(cmd.Flags().GetBool("follow-external"))
	downloadDocs := ignoredFlagError(cmd.Flags().GetBool("download-docs"))
	allowPrivate := ignoredFlagError(cmd.Flags().GetBool("allow-private-network"))
	noFrontmatter := ignoredFlagError(cmd.Flags().GetBool("no-frontmatter"))
	noTitle := ignoredFlagError(cmd.Flags().GetBool("no-title"))
	excluded := ignoredFlagError(cmd.Flags().GetStringArray("exclude"))
	allowed := ignoredFlagError(cmd.Flags().GetStringArray("allowed-path"))
	regexes := ignoredFlagError(cmd.Flags().GetStringArray("allowed-path-regex"))
	if maxBytes < 0 {
		return errors.New("max-document-bytes must be positive")
	}
	if maxBytes == 0 {
		maxBytes = 100 << 20
	}
	if err := os.MkdirAll(outputDir, 0o700); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}
	client := webcapture.NewPublicClient(webcapture.PublicClientOptions{Timeout: time.Duration(timeout) * time.Second, AllowPrivateNetwork: allowPrivate})
	crawl, err := crawler.NewCrawler(targetURL, crawler.Options{HTTPClient: client, MaxDepth: depth, UserAgent: userAgent, IgnoreRobotsTxt: ignoreRobots, RespectRobotsTxt: true, Sitemap: sitemap, FollowExternalLinks: followExternal, DownloadDocuments: downloadDocs, RequestTimeout: timeout, RequestDelay: delay, ExcludedPaths: excluded, AllowedPaths: allowed, AllowedPathRegexes: regexes, MaxDocumentBytes: maxBytes, MaxPages: limit, Silent: true})
	if err != nil {
		return err
	}
	conv, err := converter.NewConverter(converter.Options{})
	if err != nil {
		return err
	}

	var mu sync.Mutex
	entries := make(map[string]recursiveEntry)
	crawl.OnPage(recursivePageHandler(conv, noTitle, noFrontmatter, &mu, entries))
	crawl.OnDocument(func(doc crawler.Document) {
		saved := time.Now().UTC().Format(time.RFC3339)
		mu.Lock()
		entries[doc.URL] = recursiveEntry{record: captureRecord{URL: doc.URL, SavedAt: saved, Kind: "document"}, name: documentName(doc), body: doc.Body, document: true}
		mu.Unlock()
	})
	if err := crawl.StartContext(cmd.Context()); err != nil {
		return err
	}
	mu.Lock()
	keys := make([]string, 0, len(entries))
	for key := range entries {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	records, failures := writeRecursiveEntries(newOutputDirectory(outputDir), keys, entries)
	mu.Unlock()
	if err := writeRecursiveOutput(cmd, format, records); err != nil {
		return err
	}
	if len(records) == 0 {
		return errors.New("crawl produced no captures")
	}
	if failures > 0 || crawl.Errors() > 0 || crawl.RefusedDocuments() > 0 {
		return partialError{err: fmt.Errorf("%d captures written; crawl had failures", len(records)-failures)}
	}
	return nil
}

// writeRecursiveEntries reserves the page names, writes the documents and then
// the pages, so that links point at the names actually used.
func writeRecursiveEntries(directory *outputDirectory, keys []string, entries map[string]recursiveEntry) ([]captureRecord, int) {
	files := make(map[string]string, len(keys))
	for _, key := range keys {
		if item := entries[key]; !item.document {
			item.name = directory.reservePage(converter.GenerateFilename(key))
			entries[key] = item
			files[strings.TrimSuffix(key, "/")] = item.name
		}
	}
	failed := make(map[string]bool)
	for _, key := range keys {
		if item := entries[key]; item.document {
			path, err := directory.writeDocument(item.name, item.body)
			if err != nil {
				failed[key] = true
				continue
			}
			item.record.Path = path
			entries[key] = item
			files[strings.TrimSuffix(key, "/")] = filepath.Base(path)
		}
	}
	for _, key := range keys {
		if item := entries[key]; !item.document {
			path := filepath.Join(directory.path, item.name)
			if err := replaceFile(path, []byte(converter.ConvertLinksToLocal(item.markdown, item.record.URL, files))); err != nil {
				failed[key] = true
				continue
			}
			item.record.Path = path
			entries[key] = item
		}
	}
	records := make([]captureRecord, 0, len(keys))
	for _, key := range keys {
		record := entries[key].record
		if failed[key] {
			record.Path = filepath.Join(directory.path, entries[key].name)
			record.Error = "write output failed"
		}
		records = append(records, record)
	}
	return records, len(failed)
}

func writeRecursiveOutput(cmd *cobra.Command, format string, records []captureRecord) error {
	if format != textFormat {
		if err := writeCaptureOutput(cmd, format, captureOutput{SchemaVersion: schemaVersion, Captures: records}); err != nil {
			return err
		}
	} else {
		for _, record := range records {
			if _, err := fmt.Fprintln(cmd.ErrOrStderr(), record.Path); err != nil {
				return err
			}
		}
	}
	return nil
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

// ignoredFlagError preserves the zero value when a registered flag cannot be read.
func ignoredFlagError[T any](value T, err error) T {
	_ = err
	return value
}
