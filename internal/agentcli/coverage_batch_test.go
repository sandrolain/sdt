//go:build unix

package agentcli

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sandrolain/sdt/internal/acpbridge"
	"github.com/sandrolain/sdt/internal/agentipc"
	"github.com/sandrolain/sdt/internal/delegation"
)

func TestTraceTemplateCoverageEdges(t *testing.T) {
	root := t.TempDir()
	if got := sanitiseSession("a/b ?é"); got != "a_b___" {
		t.Fatalf("sanitised session = %q", got)
	}
	if got := sanitiseSession(""); got != traceNoSessionName {
		t.Fatalf("empty session = %q", got)
	}
	for _, raw := range []string{"logs/{unknown}.jsonl", "logs/{session.jsonl"} {
		if _, err := newTraceTemplate(root, raw); err == nil {
			t.Errorf("template %q accepted", raw)
		}
	}
	tmpl, err := newTraceTemplate(root, "logs/{timestamp}-{session}.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	got, err := tmpl.expand(acpbridge.RunInfo{Started: time.Unix(1, 0), Session: "a/b"})
	if err != nil || !strings.Contains(got, "a_b") {
		t.Fatalf("expanded trace path = %q, %v", got, err)
	}
	if withinRoot(root, root+"-outside") || !withinRoot(root, root) {
		t.Fatal("withinRoot boundary incorrect")
	}

	sink, err := newAgentTraceSink(root, "logs/trace.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sink.Open(acpbridge.RunInfo{}); err != nil {
		t.Fatal(err)
	}
	if _, err := sink.Open(acpbridge.RunInfo{}); err != nil {
		t.Fatal(err)
	}
	if sink.issueSentence() != "" {
		t.Fatalf("unexpected issue: %s", sink.issueSentence())
	}
	sink.report(errors.New("fixture failure"))
	sink.report(errors.New("second failure"))
	if !strings.Contains(sink.issueSentence(), "agent wire log is off") {
		t.Fatalf("missing issue sentence: %q", sink.issueSentence())
	}
	if err := sink.close(); err != nil {
		t.Fatal(err)
	}
	if err := sink.close(); err != nil {
		t.Fatal(err)
	}
}

func TestAgentAPIRejectsMalformedRequests(t *testing.T) {
	api := newTaskAPI(t.TempDir(), nil, delegation.ProcessIdentity{})
	for _, tc := range []struct {
		path, method, body string
		status             int
	}{
		{"/v1/agent/state", http.MethodPost, "", http.StatusMethodNotAllowed},
		{"/v1/agent/deactivate", http.MethodPost, "{", http.StatusBadRequest},
		{"/v1/agent/new-chat", http.MethodPost, "{}", http.StatusConflict},
		{"/v1/agent/command", http.MethodPost, "{}", http.StatusBadRequest},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("X-SDT-Protocol", fmt.Sprint(agentipc.ProtocolVersion))
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Errorf("%s status = %d, want %d (%s)", tc.path, rec.Code, tc.status, rec.Body.String())
		}
	}
}
