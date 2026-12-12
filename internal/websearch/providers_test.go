package websearch

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// env returns a getenv that knows only the variables a test declares.
func env(pairs map[string]string) func(string) string {
	return func(name string) string { return pairs[name] }
}

func TestProviderSetSkipsWhatItCannotUse(t *testing.T) {
	set, skipped, err := NewProviderSet(DefaultProviders(), env(map[string]string{"TAVILY_API_KEY": "t"}))
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if got := strings.Join(set.Names(), ","); got != "tavily" {
		t.Fatalf("usable = %q, want only tavily (the others lack a key or an endpoint)", got)
	}
	if len(skipped) != 3 {
		t.Fatalf("skipped = %+v, want the three unusable entries", skipped)
	}
	for _, want := range []string{"FIRECRAWL_API_KEY is not set", "EXA_API_KEY is not set", "no endpoint declared"} {
		found := false
		for _, s := range skipped {
			if strings.Contains(s.Skipped, want) {
				found = true
			}
		}
		if !found {
			t.Errorf("skipped reasons miss %q: %+v", want, skipped)
		}
	}
}

func TestProviderSetUsesTheDeclaredOrder(t *testing.T) {
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "quota exhausted", http.StatusTooManyRequests)
	}))
	defer failing.Close()
	answering := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]string{{"url": "https://example.com/a", "title": "A", "text": "from exa"}},
		})
	}))
	defer answering.Close()

	set, _, err := NewProviderSet([]ProviderConfig{
		{Provider: "tavily", Endpoint: failing.URL, Key: "k"},
		{Provider: "exa", Endpoint: answering.URL, Key: "k"},
	}, env(nil))
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	results, attempts, err := set.Search(context.Background(), "q", 3)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(results) != 1 || results[0].Snippet != "from exa" {
		t.Fatalf("results = %+v, want the second provider's answer", results)
	}
	if len(attempts) != 2 || attempts[0].OK || !attempts[1].OK {
		t.Fatalf("attempts = %+v, want a failure then a success", attempts)
	}
	if !strings.Contains(attempts[0].Error, "quota exhausted") {
		t.Fatalf("the failed attempt must carry the provider's sentence: %+v", attempts[0])
	}
}

func TestProviderSetNothingUsableNamesEveryReason(t *testing.T) {
	set, _, err := NewProviderSet(DefaultProviders(), env(nil))
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	_, attempts, err := set.Search(context.Background(), "q", 3)
	if err == nil || !strings.Contains(err.Error(), "no research search provider") {
		t.Fatalf("error = %v, want ErrNoProvider", err)
	}
	if len(attempts) != 4 {
		t.Fatalf("attempts = %+v, want every declared entry", attempts)
	}
	for _, name := range []string{"tavily", "firecrawl", "exa", "searxng"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("the sentence must name %q: %v", name, err)
		}
	}
}

func TestProviderSetRejectsAnUnknownProvider(t *testing.T) {
	if _, _, err := NewProviderSet([]ProviderConfig{{Provider: "bing"}}, env(nil)); err == nil {
		t.Fatal("an unknown provider must be a configuration error")
	}
}

func TestProviderKeyCanComeFromAFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tavily.key")
	if err := os.WriteFile(path, []byte("from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	set, skipped, err := NewProviderSet([]ProviderConfig{{Provider: "tavily", KeyFile: path}}, env(nil))
	if err != nil || len(skipped) != 0 {
		t.Fatalf("build: %v skipped=%+v", err, skipped)
	}
	if got := set.Names(); len(got) != 1 || got[0] != "tavily" {
		t.Fatalf("usable = %v", got)
	}
}

func TestTavilyRequestShape(t *testing.T) {
	var got map[string]any
	var auth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search" {
			t.Errorf("path = %q", r.URL.Path)
		}
		auth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&got)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]string{{"url": "https://example.com/t", "title": "T", "content": "snippet"}},
		})
	}))
	defer server.Close()

	p := &httpProvider{name: "tavily", endpoint: server.URL, key: "secret", client: server.Client()}
	results, err := p.Search(context.Background(), "vector stores", 4)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if auth != "Bearer secret" {
		t.Fatalf("Authorization = %q, want the bearer token the official client sends", auth)
	}
	if _, inBody := got["api_key"]; inBody {
		t.Fatalf("the key must not travel in the body: %+v", got)
	}
	if got["query"] != "vector stores" || got["max_results"] != float64(4) || got["search_depth"] != "basic" {
		t.Fatalf("request = %+v", got)
	}
	if len(results) != 1 || results[0].Snippet != "snippet" {
		t.Fatalf("results = %+v", results)
	}
}

func TestExaRequestShape(t *testing.T) {
	var key string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key = r.Header.Get("x-api-key")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]string{{"url": "https://example.com/e", "title": "E", "text": "exa text"}},
		})
	}))
	defer server.Close()

	p := &httpProvider{name: "exa", endpoint: server.URL, key: "exa-key", client: server.Client()}
	results, err := p.Search(context.Background(), "q", 2)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if key != "exa-key" {
		t.Fatalf("x-api-key = %q", key)
	}
	if len(results) != 1 || results[0].Snippet != "exa text" {
		t.Fatalf("results = %+v", results)
	}
}

func TestSearxngRequestShape(t *testing.T) {
	var query string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search" || r.URL.Query().Get("format") != "json" {
			t.Errorf("path = %q format = %q", r.URL.Path, r.URL.Query().Get("format"))
		}
		query = r.URL.Query().Get("q")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]string{{"url": "https://example.com/s", "title": "S", "content": "searx snippet"}},
		})
	}))
	defer server.Close()

	p := &httpProvider{name: "searxng", endpoint: server.URL, client: server.Client()}
	results, err := p.Search(context.Background(), "go vector store", 0)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if query != "go vector store" || len(results) != 1 || results[0].Snippet != "searx snippet" {
		t.Fatalf("query = %q results = %+v", query, results)
	}
}

func TestSearxngFilterSerialization(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		for key, want := range map[string]string{"q": "!google !duckduckgo query", "language": "it-IT", "categories": "general,news", "time_range": "day"} {
			if got := q.Get(key); got != want {
				t.Errorf("%s = %q, want %q", key, got, want)
			}
		}
		if q.Has("engines") {
			t.Errorf("engines parameter is not part of the documented API: %v", q)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]string{{"url": "https://example.com/a?utm_source=x", "title": "A"}, {"url": "https://example.com/a", "title": "duplicate"}}})
	}))
	defer server.Close()
	p := &httpProvider{name: ProviderSearxng, endpoint: server.URL, client: server.Client()}
	results, err := p.SearchWithOptions(context.Background(), "query", 5, QueryOptions{Language: "it-IT", Categories: []string{"general", "news"}, Engines: []string{"google", "duckduckgo"}, TimeRange: "day"})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("direct provider results=%d, deduplication belongs to the provider set", len(results))
	}
}

func TestQueryOptionsRejectUnknownTimeRange(t *testing.T) {
	if err := (QueryOptions{TimeRange: "recent"}).Validate(); err == nil {
		t.Fatal("unsupported time range accepted")
	}
}

func TestHTTPProviderRetriesTransientStatus(t *testing.T) {
	previous := waitProviderRetry
	waitProviderRetry = func(context.Context, time.Duration) error { return nil }
	defer func() { waitProviderRetry = previous }()
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if calls == 1 {
			http.Error(w, "backoff", http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]string{{"url": "https://example.com/a"}}})
	}))
	defer server.Close()
	p := &httpProvider{name: ProviderSearxng, endpoint: server.URL, client: server.Client()}
	if _, err := p.Search(context.Background(), "q", 1); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("calls=%d, want retry after transient response", calls)
	}
}

func TestHTTPProviderDoesNotRetryPermanentStatus(t *testing.T) {
	previous := waitProviderRetry
	waitProviderRetry = func(context.Context, time.Duration) error { return nil }
	defer func() { waitProviderRetry = previous }()
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		http.Error(w, "bad request", http.StatusBadRequest)
	}))
	defer server.Close()
	p := &httpProvider{name: ProviderSearxng, endpoint: server.URL, client: server.Client()}
	if _, err := p.Search(context.Background(), "q", 1); err == nil {
		t.Fatal("expected permanent status error")
	}
	if calls != 1 {
		t.Fatalf("calls=%d, want no retry", calls)
	}
}

func TestHTTPProviderStopsWhenRequestContextExpires(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		<-r.Context().Done()
	}))
	defer server.Close()
	p := &httpProvider{name: ProviderSearxng, endpoint: server.URL, client: server.Client()}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := p.Search(ctx, "q", 1); err == nil {
		t.Fatal("expected deadline error")
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("calls=%d, want no retry after context expiry", got)
	}
}

func TestSearchWithOptionsSkipsIncompatibleProvider(t *testing.T) {
	calls := 0
	searx := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Query().Get("time_range") != "month" {
			t.Errorf("time_range=%q", r.URL.Query().Get("time_range"))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]string{{"url": "https://example.com/a"}}})
	}))
	defer searx.Close()
	set, _, err := NewProviderSet([]ProviderConfig{{Provider: ProviderTavily, Endpoint: "http://unused", Key: "k"}, {Provider: ProviderSearxng, Endpoint: searx.URL}}, env(nil))
	if err != nil {
		t.Fatal(err)
	}
	results, attempts, err := set.SearchWithOptions(context.Background(), "q", 2, QueryOptions{TimeRange: "month"})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || len(attempts) != 2 || !strings.Contains(attempts[0].Skipped, "does not support") || !attempts[1].OK || calls != 1 {
		t.Fatalf("results=%+v attempts=%+v calls=%d", results, attempts, calls)
	}
}

func TestDeduplicateResultsPreservesFirstOriginalURL(t *testing.T) {
	got := deduplicateResults([]SearchResult{{URL: "https://example.com/a?utm_source=x", Title: "first"}, {URL: "https://example.com/a/", Title: "second"}, {URL: "https://example.com/a?lang=it", Title: "functional"}})
	if len(got) != 2 || got[0].URL != "https://example.com/a?utm_source=x" || got[0].CanonicalURL != "https://example.com/a" || got[1].URL != "https://example.com/a?lang=it" {
		t.Fatalf("deduplicated results = %+v", got)
	}
}

func TestHTTPProviderErrorCarriesTheBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "bad key", http.StatusUnauthorized)
	}))
	defer server.Close()
	p := &httpProvider{name: "exa", endpoint: server.URL, key: "k", client: server.Client()}
	_, err := p.Search(context.Background(), "q", 1)
	if err == nil || !strings.Contains(err.Error(), "401") || !strings.Contains(err.Error(), "bad key") {
		t.Fatalf("error = %v, want the status and the provider's sentence", err)
	}
}
