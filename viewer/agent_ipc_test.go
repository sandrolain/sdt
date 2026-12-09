//go:build unix

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sandrolain/sdt/internal/agentipc"
)

func TestAgentViewerUsesBrokerWithCoordinatorFeatures(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, ".sdt.yaml", viewerFixtureCommand())
	s, err := newServer(root)
	if err != nil {
		t.Fatal(err)
	}
	s.enableAgent("127.0.0.1")
	s.coordinatorRoles = []string{"backend"}
	s.agentCoordinatorNotifications = coordinatorReportProfile
	defer s.agent.Close()
	listener, err := agentipc.Listen(root)
	if err != nil {
		t.Fatal(err)
	}
	activation := make(chan string, 1)
	commandBody := make(chan string, 1)
	stateCalls := 0
	api := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-SDT-Protocol", fmt.Sprint(agentipc.ProtocolVersion))
		switch r.URL.Path {
		case "/v1/health":
			_, _ = fmt.Fprintf(w, `{"protocol":%d}`, agentipc.ProtocolVersion)
		case "/v1/agent/state":
			stateCalls++
			if stateCalls == 1 {
				_, _ = fmt.Fprint(w, `{"activated":false,"connected":false,"status":"idle"}`)
				return
			}
			_, _ = fmt.Fprint(w, `{"activated":true,"connected":true,"status":"active","session":"broker-session"}`)
		case "/v1/agent/activate":
			var request struct {
				RestoreSessionID string `json:"restore_session_id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&request)
			activation <- request.RestoreSessionID
			_, _ = fmt.Fprint(w, `{"activated":true,"connected":true,"status":"active","session":"broker-session"}`)
		case "/v1/agent/command":
			data, _ := io.ReadAll(r.Body)
			commandBody <- string(data)
			_, _ = fmt.Fprint(w, `{"ok":true}`)
		case "/v1/agent/events":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: {\"type\":\"state\",\"sessionId\":\"broker-session\"}\n\n")
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	})}
	serveErr := make(chan error, 1)
	go func() { serveErr <- api.Serve(listener) }()
	t.Cleanup(func() {
		_ = api.Close()
		agentipc.Cleanup(listener)
		<-serveErr
	})
	ts := httptest.NewServer(s.mux())
	t.Cleanup(ts.Close)

	stateRequest, _ := http.NewRequest(http.MethodGet, ts.URL+agentStatePath, nil)
	stateRequest.Header.Set("Origin", ts.URL)
	stateResponse, err := ts.Client().Do(stateRequest)
	if err != nil {
		t.Fatal(err)
	}
	var state agentStateResponse
	if err := json.NewDecoder(stateResponse.Body).Decode(&state); err != nil {
		t.Fatal(err)
	}
	_ = stateResponse.Body.Close()
	if state.Activated {
		t.Fatalf("initial broker state = %+v, want idle", state)
	}

	activated := post(t, ts, agentActivatePath, "", ts.URL)
	if activated.StatusCode != http.StatusOK {
		t.Fatalf("broker activation status = %d", activated.StatusCode)
	}
	if restored := <-activation; restored != "" {
		t.Fatalf("first activation restore session = %q, want empty", restored)
	}

	stateRequest, _ = http.NewRequest(http.MethodGet, ts.URL+agentStatePath, nil)
	stateRequest.Header.Set("Origin", ts.URL)
	stateResponse, err = ts.Client().Do(stateRequest)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewDecoder(stateResponse.Body).Decode(&state); err != nil {
		t.Fatal(err)
	}
	_ = stateResponse.Body.Close()
	if !state.Activated || state.Session != "broker-session" {
		t.Fatalf("broker state = %+v", state)
	}

	response := command(t, ts, map[string]any{"type": "prompt", "sessionId": "broker-session", "text": "hello"})
	if response.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(response.Body)
		t.Fatalf("broker command status = %d, body %s", response.StatusCode, data)
	}
	if got := <-commandBody; !strings.Contains(got, `"text":"hello"`) {
		t.Fatalf("broker command body = %s", got)
	}

	streamCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	streamRequest, _ := http.NewRequestWithContext(streamCtx, http.MethodGet, ts.URL+agentStreamPath, nil)
	streamRequest.Header.Set("Origin", ts.URL)
	streamResponse, err := ts.Client().Do(streamRequest)
	if err != nil {
		t.Fatal(err)
	}
	frame, err := bufio.NewReader(streamResponse.Body).ReadString('\n')
	_ = streamResponse.Body.Close()
	if err != nil || !strings.Contains(frame, `"sessionId":"broker-session"`) {
		t.Fatalf("broker stream frame = %q, err %v", frame, err)
	}
	cancel()
	reconnectCtx, reconnectCancel := context.WithCancel(context.Background())
	defer reconnectCancel()
	reconnectRequest, _ := http.NewRequestWithContext(reconnectCtx, http.MethodGet, ts.URL+agentStreamPath, nil)
	reconnectRequest.Header.Set("Origin", ts.URL)
	reconnectResponse, err := ts.Client().Do(reconnectRequest)
	if err != nil {
		t.Fatal(err)
	}
	reconnectFrame, err := bufio.NewReader(reconnectResponse.Body).ReadString('\n')
	_ = reconnectResponse.Body.Close()
	if err != nil || !strings.Contains(reconnectFrame, `"sessionId":"broker-session"`) {
		t.Fatalf("reconnected broker stream frame = %q, err %v", reconnectFrame, err)
	}
	reconnectCancel()
}
