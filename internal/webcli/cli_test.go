package webcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sandrolain/sdt/cli/utils/crawler"
	"github.com/sandrolain/sdt/internal/usage"
	"github.com/sandrolain/sdt/internal/webcapture"
	"github.com/sandrolain/sdt/internal/websearch"
	"github.com/spf13/cobra"
)

type testProvider struct{}

func TestMain(m *testing.M) {
	_ = os.Setenv("SDT_USAGE", "off")
	os.Exit(m.Run())
}

func (testProvider) Name() string { return websearch.ProviderSearxng }
func (testProvider) Search(context.Context, string, int) ([]websearch.SearchResult, error) {
	return []websearch.SearchResult{{URL: "https://example.test/a", Title: "A"}}, nil
}
func (testProvider) CreditUsage(context.Context) (int, error) { return -1, nil }

type emptyProvider struct{ testProvider }

func (emptyProvider) Search(context.Context, string, int) ([]websearch.SearchResult, error) {
	return []websearch.SearchResult{}, nil
}

type failingProvider struct{ testProvider }

func (failingProvider) Search(context.Context, string, int) ([]websearch.SearchResult, error) {
	return nil, errors.New("HTTP 401 echoed-secret-value")
}

func TestSearchRedactsProviderErrorsFromStructuredAttempts(t *testing.T) {
	previous := makeProviderSet
	makeProviderSet = func([]websearch.ProviderConfig, func(string) string) (*websearch.ProviderSet, []websearch.Attempt, error) {
		return websearch.NewProviderSetFrom(failingProvider{}, testProvider{}), nil, nil
	}
	t.Cleanup(func() { makeProviderSet = previous })
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"search", "query", "--provider", "searxng", "--endpoint", "https://search.example", "--format", "json", "--quiet"}, nil, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %q", code, stderr.String())
	}
	if strings.Contains(stdout.String(), "echoed-secret-value") || strings.Contains(stderr.String(), "echoed-secret-value") {
		t.Fatalf("provider error leaked: stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
	var got searchOutput
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Attempts) < 1 || got.Attempts[0].Error != "provider request failed" {
		t.Fatalf("attempts = %#v", got.Attempts)
	}
}

func TestOperationalCommandsRequireProjectConfiguration(t *testing.T) {
	original, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(original) })

	outside := t.TempDir()
	if err := os.Chdir(outside); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"search", "query"}, nil, &stdout, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "no SDT project found") {
		t.Fatalf("search outside a project: code=%d stderr=%q", code, stderr.String())
	}

	if err := os.WriteFile(filepath.Join(outside, ".sdt.yaml"), []byte("project: [invalid\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	code = Run(context.Background(), []string{"search", "query"}, nil, &stdout, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "invalid SDT project configuration") {
		t.Fatalf("search with malformed project configuration: code=%d stderr=%q", code, stderr.String())
	}
}

func TestSearchWritesProjectUsageRecord(t *testing.T) {
	t.Setenv("SDT_USAGE", "")
	original, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	config := "project: web-test\ngroup: web-test\nusage:\n  enabled: true\n  arguments: true\n  memory: false\n"
	if err := os.WriteFile(filepath.Join(root, ".sdt.yaml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(original) })

	previous := makeProviderSet
	makeProviderSet = func([]websearch.ProviderConfig, func(string) string) (*websearch.ProviderSet, []websearch.Attempt, error) {
		return websearch.NewProviderSetFrom(testProvider{}), nil, nil
	}
	t.Cleanup(func() { makeProviderSet = previous })
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"search", "query", "--provider", "searxng", "--endpoint", "https://search.example", "--quiet"}, nil, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("search exit=%d stderr=%q", code, stderr.String())
	}
	entries, err := usage.Read(root, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Executable != "sdtweb" || entries[0].Cmd != "search" || entries[0].Out == 0 || !entries[0].ArgvTruncated && len(entries[0].Argv) == 0 || entries[0].RSSBytes != nil {
		t.Fatalf("usage entries = %+v", entries)
	}
}

func TestSearchEmitsVersionedStructuredOutput(t *testing.T) {
	previous := makeProviderSet
	makeProviderSet = func(cfg []websearch.ProviderConfig, getenv func(string) string) (*websearch.ProviderSet, []websearch.Attempt, error) {
		if len(cfg) != 1 || cfg[0].Provider != websearch.ProviderSearxng || cfg[0].Endpoint != "https://search.example" {
			t.Fatalf("provider config = %#v", cfg)
		}
		return websearch.NewProviderSetFrom(testProvider{}), nil, nil
	}
	t.Cleanup(func() { makeProviderSet = previous })

	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"search", "query", "--provider", "searxng", "--endpoint", "https://search.example", "--format", "json", "--progress", "json"}, nil, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
	}
	var got searchOutput
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.SchemaVersion != schemaVersion || len(got.Results) != 1 || got.Results[0].URL != "https://example.test/a" {
		t.Fatalf("search output = %#v", got)
	}
	if !strings.Contains(stdout.String(), `"schema_version"`) || !strings.Contains(stdout.String(), `"canonical_url"`) {
		t.Fatalf("structured field names are not stable: %s", stdout.String())
	}
	if !strings.Contains(stderr.String(), "sdt-progress phase=search") || !strings.Contains(stderr.String(), "sdt-done ok=true exit=0") {
		t.Fatalf("progress protocol = %q", stderr.String())
	}
}

func TestSearchNoResultsIsSuccessfulAndVersioned(t *testing.T) {
	previous := makeProviderSet
	makeProviderSet = func([]websearch.ProviderConfig, func(string) string) (*websearch.ProviderSet, []websearch.Attempt, error) {
		return websearch.NewProviderSetFrom(emptyProvider{}), nil, nil
	}
	t.Cleanup(func() { makeProviderSet = previous })
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"search", "missing", "--provider", "searxng", "--endpoint", "https://search.example", "--format", "json", "--quiet"}, nil, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %q", code, stderr.String())
	}
	var got searchOutput
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.SchemaVersion != schemaVersion || len(got.Results) != 0 {
		t.Fatalf("output = %#v", got)
	}
}

func TestCrawldownReadsSingleURLFromStdinWithoutRecursiveMode(t *testing.T) {
	previous := capturePage
	calls := 0
	capturePage = func(_ context.Context, opts webcapture.Options) (webcapture.Result, error) {
		calls++
		if !opts.PublicWeb || opts.URL != "https://example.test/" {
			t.Fatalf("capture options = %#v", opts)
		}
		return webcapture.Result{Page: crawler.Page{Title: "Example"}, Markdown: "# Example\n", SavedAt: "2026-12-11T00:00:00Z"}, nil
	}
	t.Cleanup(func() { capturePage = previous })

	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"crawldown", "--urls-file", "-", "--quiet"}, strings.NewReader("https://example.test/\n"), &stdout, &stderr)
	if code != 0 || calls != 1 || !strings.Contains(stdout.String(), "# Example") {
		t.Fatalf("exit=%d calls=%d stdout=%q stderr=%q", code, calls, stdout.String(), stderr.String())
	}
}

func TestCrawldownWritesSingleFileAndReceipt(t *testing.T) {
	previous := capturePage
	capturePage = func(_ context.Context, opts webcapture.Options) (webcapture.Result, error) {
		return webcapture.Result{Page: crawler.Page{Title: "File"}, Markdown: "# File\n", SavedAt: "2026-12-11T00:00:00Z"}, nil
	}
	t.Cleanup(func() { capturePage = previous })

	path := filepath.Join(t.TempDir(), "capture.md")
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"crawldown", "https://example.test/file", "--output-file", path, "--format", "json", "--quiet"}, nil, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %q", code, stderr.String())
	}
	body, err := os.ReadFile(path)
	if err != nil || string(body) != "# File\n" {
		t.Fatalf("file body = %q, err = %v", body, err)
	}
	var got captureOutput
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Captures) != 1 || got.Captures[0].Path != path || got.Captures[0].Markdown != "" {
		t.Fatalf("capture receipt = %#v", got)
	}
}

func TestCrawldownFileListPreservesSuccessAndReturnsPartialExit(t *testing.T) {
	previous := capturePage
	capturePage = func(_ context.Context, opts webcapture.Options) (webcapture.Result, error) {
		if strings.HasSuffix(opts.URL, "/bad") {
			return webcapture.Result{}, errors.New("synthetic failure")
		}
		return webcapture.Result{Page: crawler.Page{Title: "Good"}, Markdown: "# Good\n", SavedAt: "2026-12-11T00:00:00Z"}, nil
	}
	t.Cleanup(func() { capturePage = previous })

	root := t.TempDir()
	list := filepath.Join(root, "urls.txt")
	if err := os.WriteFile(list, []byte("https://example.test/good\nhttps://example.test/bad\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(root, "out")
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"crawldown", "--urls-file", list, "--output", outDir, "--format", "json", "--quiet"}, nil, &stdout, &stderr)
	if code != 3 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(outDir, "001-good.md")); err != nil {
		t.Fatalf("successful capture missing: %v", err)
	}
	var got captureOutput
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.SchemaVersion != schemaVersion || len(got.Captures) != 2 || got.Captures[0].Path == "" || got.Captures[1].Error == "" {
		t.Fatalf("capture output = %#v", got)
	}
}

func TestCaptureURLsBoundsConcurrencyAndPreservesInputOrder(t *testing.T) {
	previous := capturePage
	var active, maximum atomic.Int32
	var sharedPacer *webcapture.HostPacer
	var pacerMu sync.Mutex
	capturePage = func(_ context.Context, opts webcapture.Options) (webcapture.Result, error) {
		pacerMu.Lock()
		if opts.HostPacer == nil {
			t.Fatal("capture received no shared host pacer")
		}
		if sharedPacer == nil {
			sharedPacer = opts.HostPacer
		} else if sharedPacer != opts.HostPacer {
			t.Fatal("captures did not share one host pacer")
		}
		pacerMu.Unlock()
		current := active.Add(1)
		defer active.Add(-1)
		for old := maximum.Load(); current > old && !maximum.CompareAndSwap(old, current); old = maximum.Load() {
		}
		if strings.HasSuffix(opts.URL, "/first") {
			time.Sleep(30 * time.Millisecond)
		}
		return webcapture.Result{Page: crawler.Page{Title: opts.URL}, Markdown: opts.URL}, nil
	}
	t.Cleanup(func() { capturePage = previous })

	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	urls := []string{"https://example.test/first", "https://example.test/second", "https://example.test/third"}
	records, successes, failures := captureURLs(cmd, urls, "", "", 1, 0, 2, false, false, false, "sdt/1.0", false, nil)
	if successes != 3 || failures != 0 || maximum.Load() != 2 {
		t.Fatalf("successes=%d failures=%d max-active=%d", successes, failures, maximum.Load())
	}
	for index, record := range records {
		if record.URL != urls[index] || record.Markdown != urls[index] {
			t.Fatalf("record %d = %#v", index, record)
		}
	}
}

func TestCrawldownRecursivelyCapturesLocalSiteOnlyWithExplicitFlag(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			_, _ = fmt.Fprint(w, "User-agent: *\nAllow: /\n")
			return
		}
		if r.URL.Path == "/file.pdf" {
			w.Header().Set("Content-Type", "application/pdf")
			_, _ = fmt.Fprint(w, "document")
			return
		}
		if r.URL.Path == "/" {
			_, _ = fmt.Fprint(w, `<html><head><title>Home</title></head><body><main><a href="/child">Child</a><a href="/file.pdf">PDF</a></main></body></html>`)
			return
		}
		_, _ = fmt.Fprint(w, `<html><head><title>Child</title></head><body><main><p>Child content</p></main></body></html>`)
	}))
	defer server.Close()
	output := filepath.Join(t.TempDir(), "site")
	var stdout, stderr bytes.Buffer
	args := []string{"crawldown", server.URL, "--output", output, "--depth", "2", "--download-docs", "--format", "json", "--quiet"}
	if code := Run(context.Background(), args, nil, &stdout, &stderr); code != 1 {
		t.Fatalf("private crawl without opt-in: exit=%d stderr=%q", code, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	args = append(args, "--allow-private-network")
	if code := Run(context.Background(), args, nil, &stdout, &stderr); code != 0 {
		t.Fatalf("private crawl with opt-in: exit=%d stderr=%q", code, stderr.String())
	}
	files, err := filepath.Glob(filepath.Join(output, "*.md"))
	if err != nil || len(files) != 2 {
		t.Fatalf("crawl files=%v err=%v", files, err)
	}
	documents, err := filepath.Glob(filepath.Join(output, "*.pdf"))
	if err != nil || len(documents) != 1 {
		t.Fatalf("crawl documents=%v err=%v", documents, err)
	}
}

func TestCrawldownPreservesArticleTablesAndSurroundingContent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			_, _ = fmt.Fprint(w, "User-agent: *\nAllow: /\n")
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<!doctype html><html><head><title>Specifiche tecniche</title></head><body>
		<nav>Navigation noise</nav>
		<main><article><h1>Specifiche tecniche</h1><p>Un testo introduttivo sull’estrazione. Texte français pour vérifier les caractères accentués.</p>
		<table><thead><tr><th>Componente</th><th>Valore</th><th>Riferimento</th></tr></thead><tbody>
		<tr><td>Parser</td><td>Markdown</td><td><a href="/docs/parser">documentazione</a></td></tr>
		<tr><td>Crawler</td><td>HTML</td><td>locale</td></tr></tbody></table>
		<pre><code>func parse(input string) error { return nil }</code></pre>
		</article></main><footer>Footer noise</footer></body></html>`)
	}))
	defer server.Close()

	var stdout, stderr bytes.Buffer
	args := []string{"crawldown", server.URL, "--allow-private-network", "--quiet"}
	if code := Run(context.Background(), args, nil, &stdout, &stderr); code != 0 {
		t.Fatalf("exit=%d stderr=%q", code, stderr.String())
	}
	markdown := stdout.String()
	for _, expected := range []string{"Componente", "Valore", "Parser", "Markdown", "documentazione", "/docs/parser", "func parse", "Texte français"} {
		if !strings.Contains(markdown, expected) {
			t.Errorf("Markdown missing %q: %s", expected, markdown)
		}
	}
	for _, excluded := range []string{"Navigation noise", "Footer noise"} {
		if strings.Contains(markdown, excluded) {
			t.Errorf("Markdown retained %q: %s", excluded, markdown)
		}
	}
	if !strings.Contains(markdown, "| Componente | Valore | Riferimento |") {
		t.Errorf("HTML table was not converted to a Markdown table: %s", markdown)
	}
}

func TestConfigRejectsLiteralCredentialFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(path, []byte("providers:\n  - name: tavily\n    key: do-not-accept\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadConfig(path); err == nil {
		t.Fatal("config accepted a literal API key")
	}
}
