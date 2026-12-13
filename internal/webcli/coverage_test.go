package webcli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sandrolain/sdt/cli/utils/crawler"
	"github.com/sandrolain/sdt/internal/webcapture"
	"github.com/sandrolain/sdt/internal/websearch"
)

type snippetProvider struct{ testProvider }

func (snippetProvider) Search(context.Context, string, int) ([]websearch.SearchResult, error) {
	return []websearch.SearchResult{{URL: "https://example.test/a", Title: "A", Snippet: "A useful result"}}, nil
}

func (snippetProvider) SearchWithOptions(_ context.Context, query string, _ int, options websearch.QueryOptions) ([]websearch.SearchResult, error) {
	if query != "query" || options.Language != "fr" || len(options.Categories) != 2 || len(options.Engines) != 1 || options.TimeRange != "month" {
		return nil, errors.New("resolved query options differ from environment")
	}
	return []websearch.SearchResult{{URL: "https://example.test/a", Title: "A", Snippet: "A useful result"}}, nil
}

func TestSearchSupportsTextYAMLAndEnvironmentResolution(t *testing.T) {
	previous := makeProviderSet
	makeProviderSet = func(cfg []websearch.ProviderConfig, _ func(string) string) (*websearch.ProviderSet, []websearch.Attempt, error) {
		if len(cfg) != 1 || cfg[0].Provider != websearch.ProviderSearxng || cfg[0].Endpoint != "https://search.example" {
			t.Fatalf("provider config = %#v", cfg)
		}
		return websearch.NewProviderSetFrom(snippetProvider{}), nil, nil
	}
	t.Cleanup(func() { makeProviderSet = previous })
	t.Setenv("SDTWEB_PROVIDERS", "searxng")
	t.Setenv("SDTWEB_ENDPOINT", "https://search.example")
	t.Setenv("SDTWEB_RESULT_LIMIT", "5")
	t.Setenv("SDTWEB_TIMEOUT_SECONDS", "10")
	t.Setenv("SDTWEB_LANGUAGE", "fr")
	t.Setenv("SDTWEB_CATEGORIES", "general,news")
	t.Setenv("SDTWEB_ENGINES", "google")
	t.Setenv("SDTWEB_TIME_RANGE", "month")

	for _, format := range []string{"text", "yaml"} {
		t.Run(format, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := Run(context.Background(), []string{"search", "query", "--format", format, "--quiet"}, nil, &stdout, &stderr)
			if code != 0 {
				t.Fatalf("exit = %d, stderr = %q", code, stderr.String())
			}
			if !strings.Contains(stdout.String(), "https://example.test/a") {
				t.Fatalf("output = %q", stdout.String())
			}
			if format == "text" && !strings.Contains(stdout.String(), "A useful result") {
				t.Fatalf("text output omitted snippet: %q", stdout.String())
			}
			if format == "yaml" && !strings.Contains(stdout.String(), "schema_version: 1") {
				t.Fatalf("YAML output omitted schema version: %q", stdout.String())
			}
		})
	}
}

func TestLoadConfigValidatesProviderDefinitions(t *testing.T) {
	valid := filepath.Join(t.TempDir(), "valid.yml")
	if err := os.WriteFile(valid, []byte("providers:\n  - name: searxng\n    endpoint: https://search.example\n    api_key_env: SEARCH_KEY\ntimeout_seconds: 7\nresult_limit: 4\nlanguage: fr\ncategories: [general]\nengines: [google]\ntime_range: month\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig(valid)
	if err != nil {
		t.Fatal(err)
	}
	providers, err := cfg.providerConfigs(nil, "")
	if err != nil || len(providers) != 1 || providers[0].Endpoint != "https://search.example" || providers[0].KeyEnv != "SEARCH_KEY" {
		t.Fatalf("provider configs = %#v, error = %v", providers, err)
	}
	if cfg.TimeoutSeconds != 7 || cfg.ResultLimit != 4 || cfg.Language != "fr" || cfg.TimeRange != "month" {
		t.Fatalf("loaded config = %#v", cfg)
	}

	cases := map[string]string{
		"blank provider":     "providers:\n  - name: '  '\n",
		"invalid key env":    "providers:\n  - name: searxng\n    api_key_env: BAD=NAME\n",
		"invalid endpoint":   "providers:\n  - name: searxng\n    endpoint: ftp://search.example\n",
		"unknown field":      "providers:\n  - name: searxng\n    key: literal\n",
		"malformed document": "providers: [\n",
	}
	for name, contents := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "bad.yml")
			if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := loadConfig(path); err == nil {
				t.Fatal("invalid config was accepted")
			}
		})
	}
	if _, err := loadConfig(filepath.Join(t.TempDir(), "missing.yml")); err == nil {
		t.Fatal("missing config file was accepted")
	}
	if _, err := (config{}).providerConfigs(nil, ""); err == nil {
		t.Fatal("empty provider list was accepted")
	}
}

func TestSearchRejectsInvalidEnvironmentAndOutputFormat(t *testing.T) {
	t.Setenv("SDTWEB_PROVIDERS", "")
	t.Setenv("SDTWEB_CONFIG", "")
	t.Setenv("SDTWEB_ENDPOINT", "")
	previous := makeProviderSet
	makeProviderSet = func([]websearch.ProviderConfig, func(string) string) (*websearch.ProviderSet, []websearch.Attempt, error) {
		return websearch.NewProviderSetFrom(testProvider{}), nil, nil
	}
	t.Cleanup(func() { makeProviderSet = previous })

	for _, args := range [][]string{
		{"search", "query", "--provider", "searxng", "--endpoint", "https://search.example", "--format", "xml", "--quiet"},
		{"search", "query", "--quiet"},
	} {
		var stdout, stderr bytes.Buffer
		code := Run(context.Background(), args, nil, &stdout, &stderr)
		if code != 1 {
			t.Fatalf("args %q: exit = %d, stderr = %q", args, code, stderr.String())
		}
	}
	t.Setenv("SDTWEB_RESULT_LIMIT", "not-an-integer")
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"search", "query", "--provider", "searxng", "--endpoint", "https://search.example", "--quiet"}, nil, &stdout, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "SDTWEB_RESULT_LIMIT must be an integer") {
		t.Fatalf("invalid environment result: exit=%d, stderr=%q", code, stderr.String())
	}
}

func TestCrawldownRejectsBadInputsAndPreservesTextPartialSuccess(t *testing.T) {
	previous := capturePage
	capturePage = func(_ context.Context, opts webcapture.Options) (webcapture.Result, error) {
		if strings.HasSuffix(opts.URL, "/bad") {
			return webcapture.Result{}, errors.New("synthetic capture failure")
		}
		return webcapture.Result{Page: crawler.Page{Title: "Good"}, Markdown: "# Good\n", SavedAt: "2026-12-11T00:00:00Z"}, nil
	}
	t.Cleanup(func() { capturePage = previous })

	invalidList := filepath.Join(t.TempDir(), "invalid.txt")
	if err := os.WriteFile(invalidList, []byte("not a URL\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"crawldown", "--quiet"},
		{"crawldown", "https://example.test/a", "--urls-file", "-", "--quiet"},
		{"crawldown", "https://example.test/a", "--output-file", "capture.md", "--output", "out", "--quiet"},
		{"crawldown", "--urls-file", invalidList, "--quiet"},
		{"crawldown", "https://example.test/a", "--timeout", "-1", "--quiet"},
	} {
		var stdout, stderr bytes.Buffer
		code := Run(context.Background(), args, nil, &stdout, &stderr)
		if code != 1 {
			t.Fatalf("args %q: exit = %d, stdout=%q stderr=%q", args, code, stdout.String(), stderr.String())
		}
	}

	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"crawldown", "https://example.test/good", "https://example.test/bad", "https://example.test/good2", "--quiet"}, nil, &stdout, &stderr)
	if code != 3 || !strings.Contains(stdout.String(), "# Good") || !strings.Contains(stdout.String(), "\n---\n") || !strings.Contains(stderr.String(), "failed capture 2") {
		t.Fatalf("partial text result: exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

func TestCrawldownWritesTextDirectoryReceiptAndReportsFileErrors(t *testing.T) {
	previous := capturePage
	capturePage = func(_ context.Context, opts webcapture.Options) (webcapture.Result, error) {
		return webcapture.Result{Page: crawler.Page{Title: "Page"}, Markdown: "# Page\n", SavedAt: "2026-12-11T00:00:00Z"}, nil
	}
	t.Cleanup(func() { capturePage = previous })

	root := t.TempDir()
	outDir := filepath.Join(root, "captures")
	list := filepath.Join(root, "urls.txt")
	if err := os.WriteFile(list, []byte("https://example.test/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"crawldown", "--urls-file", list, "--output", outDir, "--quiet"}, nil, &stdout, &stderr)
	if code != 0 || !strings.Contains(stderr.String(), "001-example.test.md") {
		t.Fatalf("directory receipt: exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if body, err := os.ReadFile(filepath.Join(outDir, "001-example.test.md")); err != nil || string(body) != "# Page\n" {
		t.Fatalf("saved capture = %q, error = %v", body, err)
	}

	stdout.Reset()
	stderr.Reset()
	missingParent := filepath.Join(root, "missing", "capture.md")
	code = Run(context.Background(), []string{"crawldown", "https://example.test/file", "--output-file", missingParent, "--quiet"}, nil, &stdout, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "all URL captures failed") {
		t.Fatalf("write failure: exit=%d stderr=%q", code, stderr.String())
	}
}
