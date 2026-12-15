package toolbox

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHTTPCommandPreservesRequestContract(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		if r.Method != http.MethodPost || string(body) != "payload" || r.Header.Get("X-Test") != "value" {
			t.Errorf("request = %s %q headers %v", r.Method, body, r.Header)
		}
		if !strings.HasPrefix(r.UserAgent(), "sdt/") {
			t.Errorf("User-Agent = %q", r.UserAgent())
		}
		_, _ = io.WriteString(w, "response")
	}))
	defer server.Close()

	out := execute(t, httpCmd, nil, "--no-env", "--method", "POST", "--url", server.URL, "--input", "payload", "--header", "X-Test: value")
	if string(out) != "response" {
		t.Fatalf("response body = %q", out)
	}
}
