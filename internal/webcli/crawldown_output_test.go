package webcli

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/sandrolain/sdt/cli/utils/crawler"
	"github.com/sandrolain/sdt/internal/webcapture"
)

const originalContent = "original"

func writeOriginal(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(originalContent), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertOriginal(t *testing.T, path string) {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil || string(body) != originalContent {
		t.Errorf("%s = %q, error = %v; want it untouched", filepath.Base(path), body, err)
	}
}

// plantEscape creates outDir/name as a symlink to a file outside outDir and
// returns that outside file.
func plantEscape(t *testing.T, outDir, name string) string {
	t.Helper()
	outside := filepath.Join(t.TempDir(), "outside")
	writeOriginal(t, outside)
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(outDir, name)); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	return outside
}

func runBatchCapture(t *testing.T, outDir, documentName string) {
	t.Helper()
	previous := capturePage
	capturePage = func(context.Context, webcapture.Options) (webcapture.Result, error) {
		return webcapture.Result{
			Page:      crawler.Page{Title: "Page"},
			Markdown:  "# Page\n",
			Documents: []crawler.Document{{URL: "https://example.test/d", Disposition: `attachment; filename="` + documentName + `"`, Body: []byte("server")}},
		}, nil
	}
	t.Cleanup(func() { capturePage = previous })
	list := filepath.Join(t.TempDir(), "urls.txt")
	if err := os.WriteFile(list, []byte("https://example.test/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"crawldown", "--urls-file", list, "--output", outDir, "--download-docs", "--quiet"}, nil, &stdout, &stderr)
	t.Logf("exit=%d stderr=%q", code, stderr.String())
}

func runRecursiveCapture(t *testing.T, outDir, documentName string) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			_, _ = fmt.Fprint(w, "User-agent: *\nAllow: /\n")
		case "/file.pdf":
			w.Header().Set("Content-Type", "application/pdf")
			w.Header().Set("Content-Disposition", `attachment; filename="`+documentName+`"`)
			_, _ = fmt.Fprint(w, "server")
		default:
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprint(w, `<html><head><title>Home</title></head><body><main><p>Home</p><a href="/file.pdf">PDF</a></main></body></html>`)
		}
	}))
	t.Cleanup(server.Close)
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"crawldown", server.URL, "--output", outDir, "--download-docs", "--allow-private-network", "--quiet"}, nil, &stdout, &stderr)
	t.Logf("exit=%d stderr=%q", code, stderr.String())
}

func TestCrawldownDoesNotLetServerNamesDamageFiles(t *testing.T) {
	modes := []struct {
		name string
		page string
		run  func(*testing.T, string, string)
	}{
		{"batch", "001-example.test.md", runBatchCapture},
		{"recursive", "index.md", runRecursiveCapture},
	}
	for _, mode := range modes {
		t.Run(mode.name+"/document overwrites existing file", func(t *testing.T) {
			outDir := t.TempDir()
			existing := filepath.Join(outDir, "notes.txt")
			writeOriginal(t, existing)
			mode.run(t, outDir, "notes.txt")
			assertOriginal(t, existing)
		})
		t.Run(mode.name+"/document overwrites captured page", func(t *testing.T) {
			outDir := t.TempDir()
			mode.run(t, outDir, mode.page)
			body, err := os.ReadFile(filepath.Join(outDir, mode.page))
			if err != nil || string(body) == "server" {
				t.Errorf("page = %q, error = %v; want the page, not the document", body, err)
			}
		})
		t.Run(mode.name+"/document follows symlink outside output", func(t *testing.T) {
			outDir := filepath.Join(t.TempDir(), "out")
			outside := plantEscape(t, outDir, "notes.txt")
			mode.run(t, outDir, "notes.txt")
			assertOriginal(t, outside)
		})
		t.Run(mode.name+"/page follows symlink outside output", func(t *testing.T) {
			outDir := filepath.Join(t.TempDir(), "out")
			outside := plantEscape(t, outDir, mode.page)
			mode.run(t, outDir, "report.pdf")
			assertOriginal(t, outside)
		})
	}
}
