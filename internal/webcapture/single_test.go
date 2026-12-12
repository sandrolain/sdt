package webcapture

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCaptureSingleCanceledContext(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<html><body><main><p>content</p></main></body></html>"))
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := CaptureSingle(ctx, Options{URL: server.URL}); !errors.Is(err, context.Canceled) {
		t.Fatalf("CaptureSingle() error = %v, want context.Canceled", err)
	}
}

func TestCaptureSingleRendersTitleAndFrontmatter(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<html><head><title>Fixture page</title><meta name=\"description\" content=\"Fixture description\"></head><body><main><p>Fixture body.</p></main></body></html>"))
	}))
	defer server.Close()

	result, err := CaptureSingle(context.Background(), Options{URL: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	if result.Page.Title != "Fixture page" || result.SavedAt == "" {
		t.Fatalf("result metadata = %#v", result)
	}
	if !strings.HasPrefix(result.Markdown, "---\n") || !strings.Contains(result.Markdown, "# Fixture page") || !strings.Contains(result.Markdown, "Fixture body.") {
		t.Fatalf("markdown = %q", result.Markdown)
	}
}

func TestCaptureSingleCanOmitFrontmatterAndTitle(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<html><head><title>Fixture page</title></head><body><main><p>Fixture body.</p></main></body></html>"))
	}))
	defer server.Close()

	result, err := CaptureSingle(context.Background(), Options{URL: server.URL, HTTPClient: server.Client(), NoFrontmatter: true, NoTitle: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(result.Markdown, "---\n") || strings.HasPrefix(result.Markdown, "# Fixture page") {
		t.Fatalf("optional metadata was emitted: %q", result.Markdown)
	}
}

func TestCaptureSingleRejectsMalformedURL(t *testing.T) {
	if _, err := CaptureSingle(context.Background(), Options{URL: "://bad"}); err == nil {
		t.Fatal("malformed URL was accepted")
	}
}
