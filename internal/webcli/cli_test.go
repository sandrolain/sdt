package webcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sandrolain/sdt/cli/utils/crawler"
	"github.com/sandrolain/sdt/internal/webcapture"
	"github.com/sandrolain/sdt/internal/websearch"
)

type testProvider struct{}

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

func TestConfigRejectsLiteralCredentialFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(path, []byte("providers:\n  - name: tavily\n    key: do-not-accept\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadConfig(path); err == nil {
		t.Fatal("config accepted a literal API key")
	}
}
