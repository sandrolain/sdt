package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sandrolain/sdt/internal/acpbridge"
	"github.com/sandrolain/sdt/internal/acpbridge/acptest"
	"github.com/sandrolain/sdt/internal/acpfixture"
	"github.com/sandrolain/sdt/internal/delegation"
)

// TestViewerACPFixtureProcessHelper is selected as the agent command in the stdio
// integration test, so the test exercises the viewer's real subprocess transport.
func TestViewerACPFixtureProcessHelper(t *testing.T) {
	script := acpfixture.Script(os.Getenv("SDT_VIEWER_ACP_FIXTURE_SCRIPT"))
	if script == "" {
		t.Skip("fixture helper only runs in the spawned agent process")
	}
	if err := acpfixture.Serve(os.Stdin, os.Stdout, script); err != nil {
		t.Fatalf("serve fixture: %v", err)
	}
}

func viewerFixtureCommand() string {
	return fmt.Sprintf("agent:\n  command:\n    - %q\n    - -test.run=^TestViewerACPFixtureProcessHelper$\n", os.Args[0])
}

// newAgentViewer builds the viewer over a temp root, with the bridge available as a
// loopback bind makes it.
func newAgentViewer(t *testing.T) (*server, *httptest.Server) {
	t.Helper()
	s, err := newServer(t.TempDir())
	if err != nil {
		t.Fatalf("newServer: %v", err)
	}
	enableTestAgent(s, "127.0.0.1")
	ts := httptest.NewServer(s.mux())
	t.Cleanup(ts.Close)
	return s, ts
}

func enableTestAgent(s *server, host string) {
	s.agentBrokerBootstrap = func() error { return nil }
	s.enableAgent(host)
}

func TestViewerCoordinatorReadsStandaloneBrokerState(t *testing.T) {
	root := t.TempDir()
	store := delegation.NewOrchestrationStore(root)
	if err := store.WriteCoordinatorBrokerState(delegation.CoordinatorBrokerState{Worker: &delegation.ProcessIdentity{}}); err != nil {
		t.Fatal(err)
	}
	s := &server{root: root}
	enableTestAgent(s, "127.0.0.1")
	t.Cleanup(func() {
		if err := s.agent.Close(); err != nil {
			t.Errorf("close agent bridge: %v", err)
		}
	})
	if got, want := s.coordinatorStore.Root(), store.Root(); got != want {
		t.Fatalf("viewer coordinator store = %q, want standalone broker store %q", got, want)
	}
	if got := s.coordinatorStore.ReadCoordinatorBrokerHealth().Status; got != delegation.CoordinatorBrokerUnknown {
		t.Fatalf("health from persisted standalone broker record = %q, want unknown for its invalid process identity", got)
	}
}

// post sends a viewer request carrying the server's own origin, as a browser does.
func post(t *testing.T, ts *httptest.Server, path, body, origin string) *http.Response {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, ts.URL+path, bytes.NewBufferString(body))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if origin != "" {
		request.Header.Set("Origin", origin)
	}
	response, err := ts.Client().Do(request)
	if err != nil {
		t.Fatalf("post %s: %v", path, err)
	}
	t.Cleanup(func() { _ = response.Body.Close() })
	return response
}

// command posts one command envelope the way the panel does.
func command(t *testing.T, ts *httptest.Server, envelope any) *http.Response {
	t.Helper()
	body, err := json.Marshal(envelope)
	if err != nil {
		t.Fatalf("marshal command: %v", err)
	}
	return post(t, ts, agentCommandPath, string(body), ts.URL)
}

// askedTimes counts the times the agent was asked a method: how a test sees that a join
// opened no session.
func askedTimes(agent *acptest.Agent, method string) int {
	count := 0
	for _, asked := range agent.Methods() {
		if asked == method {
			count++
		}
	}
	return count
}

// activateOnSocket puts the bridge on a live agent without going through the HTTP
// surface. The viewer's activation now starts the process the project declared, which is
// what the refusal and start-failure tests below exercise; what these tests need is a live
// agent behind the surface, and how it got there is the bridge's own business.
func activateOnSocket(t *testing.T, s *server, socket string) {
	t.Helper()
	if _, err := s.agent.Activate(context.Background(), socket); err != nil {
		t.Fatalf("activating the bridge on %s: %v", socket, err)
	}
}

// streamReader is one open SSE response, read frame by frame.
type streamReader struct {
	response *http.Response
	scanner  *bufio.Scanner
}

// openStream opens the stream with the origin a browser sends. A refusal is an
// ordinary response, so the caller checks the status before reading frames.
func openStream(t *testing.T, ts *httptest.Server, origin string) *streamReader {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, ts.URL+agentStreamPath, nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if origin != "" {
		request.Header.Set("Origin", origin)
	}
	response, err := ts.Client().Do(request)
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	t.Cleanup(func() { _ = response.Body.Close() })
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	return &streamReader{response: response, scanner: scanner}
}

// next reads the next state frame. It blocks until one arrives; a stream that ended
// fails the test rather than hanging it.
func (s *streamReader) next(t *testing.T) acpbridge.StateEnvelope {
	t.Helper()
	for s.scanner.Scan() {
		line := s.scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue // a comment or the blank line between frames
		}
		var envelope acpbridge.StateEnvelope
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &envelope); err != nil {
			t.Fatalf("state frame: %v (%s)", err, line)
		}
		return envelope
	}
	t.Fatalf("the stream ended: %v", s.scanner.Err())
	return acpbridge.StateEnvelope{}
}

// nextFrame returns the next data line verbatim: a status frame is not a
// StateEnvelope, so the decoded reader above cannot carry it.
func (s *streamReader) nextFrame(t *testing.T, what string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !s.scanner.Scan() {
			break
		}
		line := s.scanner.Text()
		if strings.HasPrefix(line, "data: ") {
			return strings.TrimPrefix(line, "data: ")
		}
	}
	t.Fatalf("no %s arrived", what)
	return ""
}

// nextUntil reads frames until one satisfies the predicate.
func (s *streamReader) nextUntil(t *testing.T, what string, ok func(acpbridge.StateEnvelope) bool) acpbridge.StateEnvelope {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if state := s.next(t); ok(state) {
			return state
		}
	}
	t.Fatalf("no frame arrived %s", what)
	return acpbridge.StateEnvelope{}
}

// The state endpoint is the only one reachable before activation, and an inert
// bridge has dialled nothing.
func TestAgentStateIsReachableAndInert(t *testing.T) {
	s, ts := newAgentViewer(t)
	agent := acptest.NewAgent(t, acptest.Streams("hello"))

	state := getState(t, ts)
	if state.Activated || state.Connected || state.Session != "" || state.Error != "" {
		t.Fatalf("an inert bridge reported %+v", state)
	}
	if len(state.Models) != 0 {
		t.Fatalf("a project that declares no models sent %v", state.Models)
	}
	if got := agent.Connections(); got != 0 {
		t.Fatalf("the agent accepted %d connections before activation", got)
	}
	if s.agent.Activated() {
		t.Fatal("the bridge reports itself activated")
	}
}

// A cross-origin activation, and one with no origin at all, are both refused: the
// bridge's only intended caller is the panel in the user's own page.
func TestAgentActivationRefusesAForeignOrigin(t *testing.T) {
	_, ts := newAgentViewer(t)
	agent := acptest.NewAgent(t, acptest.Streams("hello"))

	cases := []struct {
		name   string
		origin string
	}{
		{"a foreign origin", "http://someone-else.test"},
		{"no origin at all", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			response := post(t, ts, agentActivatePath, "", tc.origin)
			if response.StatusCode != http.StatusForbidden {
				t.Fatalf("the activation answered %d, want 403", response.StatusCode)
			}
		})
	}
	if got := agent.Connections(); got != 0 {
		t.Fatalf("a refused activation dialled the agent %d times", got)
	}
}

// A live agent behind the surface, and the state the browser then reads: the process
// view, the session, and the command and model the project declared.
func TestAgentStateReportsTheLiveAgent(t *testing.T) {
	s, ts := newAgentViewer(t)
	agent := acptest.NewAgent(t, acptest.Streams("hello"))
	s.agentCommand = []string{"opencode", "acp"}
	s.agentModels = []string{"opencode/big-pickle"}
	activateOnSocket(t, s, agent.Path())

	if got, want := agent.Methods(), []string{"initialize", "session/new"}; len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("the agent was asked %v", got)
	}
	state := getState(t, ts)
	if !state.Activated || !state.Connected || state.Session == "" {
		t.Fatalf("the activated state is %+v", state)
	}
	if state.Session != s.agent.SessionID() || state.SessionIdentity != "direct:"+state.Session {
		t.Fatalf("the state names session %q (%q), the bridge holds %q", state.Session, state.SessionIdentity, s.agent.SessionID())
	}
	if state.Status != string(acpbridge.StatusActive) {
		t.Fatalf("a live agent is active, the state says %q", state.Status)
	}
	if len(state.Command) != 2 || state.Command[0] != "opencode" {
		t.Fatalf("the state must carry the command the project declared, got %v", state.Command)
	}
	// The panel says which model a session starts on before the reader sends anything; the
	// declaration is the only place that can come from.
	if state.Model != "opencode/big-pickle" {
		t.Fatalf("the state must carry the model the project declared, got %q", state.Model)
	}
	// The panel's picker offers the declared models and nothing else, so the list has to
	// reach the browser: it is the project's own order, not the agent's.
	if len(state.Models) != 1 || state.Models[0] != "opencode/big-pickle" {
		t.Fatalf("the state must carry the declared model list, got %v", state.Models)
	}
}

// The state read carries the argv and the models the project declared, so it keeps
// the same strict own-origin boundary as the endpoints that start and command the
// agent: a foreign, malformed, empty or wildcard Host cannot be made same-origin by
// a matching Origin or a same-origin fetch marker, and a missing Origin is accepted
// only with the one marker a page cannot forge.
func TestAgentStateKeepsTheAgentOriginBoundary(t *testing.T) {
	s, ts := newAgentViewer(t)
	s.agentCommand = []string{"declared-agent", "--secret-argv"}
	s.agentModels = []string{"declared-model"}

	// The viewer's own page reads the declaration.
	state := getState(t, ts)
	if len(state.Command) != 2 || state.Command[1] != "--secret-argv" {
		t.Fatalf("the state must carry the command the project declared, got %v", state.Command)
	}

	// A browser may omit Origin on a same-origin request; Sec-Fetch-Site is the
	// proof the gate accepts in its place.
	if response := stateRequest(t, ts, "", "same-origin"); response.StatusCode != http.StatusOK {
		t.Fatalf("a same-origin fetch with no Origin answered %d, want 200", response.StatusCode)
	}

	cases := []struct {
		name   string
		host   string
		origin string
		site   string
	}{
		{"a foreign origin", "127.0.0.1:8791", "http://someone-else.test", ""},
		{"no origin at all", "127.0.0.1:8791", "", ""},
		{"no origin, a cross-site fetch", "127.0.0.1:8791", "", "cross-site"},
		{"a matching origin but a cross-site marker", "127.0.0.1:8791", "http://127.0.0.1:8791", "cross-site"},
		{"a foreign host with a matching origin", "evil.example:8791", "http://evil.example:8791", ""},
		{"a foreign host with the viewer's origin", "evil.example:8791", "http://127.0.0.1:8791", ""},
		{"a foreign host with a same-origin marker", "evil.example:8791", "", "same-origin"},
		{"an empty host with a same-origin marker", "", "", "same-origin"},
		{"the wildcard host", "0.0.0.0:8791", "http://0.0.0.0:8791", ""},
		{"the all-interfaces host without a port", "0.0.0.0", "http://0.0.0.0", ""},
		{"a malformed host", "]", "", "same-origin"},
		{"an empty bracket pair", "[]", "", "same-origin"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, agentStatePath, nil)
			request.Host = tc.host
			if tc.origin != "" {
				request.Header.Set("Origin", tc.origin)
			}
			if tc.site != "" {
				request.Header.Set("Sec-Fetch-Site", tc.site)
			}
			recorder := httptest.NewRecorder()
			s.mux().ServeHTTP(recorder, request)
			if recorder.Code != http.StatusForbidden {
				t.Fatalf("the state answered %d, want 403", recorder.Code)
			}
			if body := recorder.Body.String(); strings.Contains(body, "secret-argv") {
				t.Fatalf("a refused state leaked the declared argv: %s", body)
			}
		})
	}
}

// The refusal that matters most: a request can ask the viewer to start the agent the
// project declared, and can never name what is executed. Each of these bodies tries, and
// is refused by name rather than ignored — an ignored field is how a page learns nothing
// and a reader learns nothing.
func TestAgentActivationRefusesACommandFromTheRequest(t *testing.T) {
	_, ts := newAgentViewer(t)
	for _, body := range []string{
		`{"command":["sh","-c","echo pwned"]}`,
		`{"argv":["sh"]}`,
		`{"socket":"/tmp/whatever.sock"}`,
	} {
		response := post(t, ts, agentActivatePath, body, ts.URL)
		if response.StatusCode != http.StatusForbidden {
			t.Fatalf("an activation naming a command answered %d, want 403", response.StatusCode)
		}
		refusal, err := readBody(response)
		if err != nil {
			t.Fatalf("body: %v", err)
		}
		if !strings.Contains(refusal, ".sdt.yaml") {
			t.Fatalf("the refusal must say where a command comes from, got %q", refusal)
		}
	}
}

// A project that declares no agent: the reader is told which key to set instead of being
// shown a form, and nothing is spawned.
func TestAgentActivationWithoutAConfiguredAgent(t *testing.T) {
	_, ts := newAgentViewer(t)
	response := post(t, ts, agentActivatePath, "", ts.URL)
	if response.StatusCode != http.StatusConflict {
		t.Fatalf("a project with no agent answered %d, want 409", response.StatusCode)
	}
	refusal, err := readBody(response)
	if err != nil {
		t.Fatalf("body: %v", err)
	}
	if !strings.Contains(refusal, "agent.command") {
		t.Fatalf("the refusal must name the key to set, got %q", refusal)
	}
}

// The wiring end to end at the surface: the command the project declared is what the
// start tries to run, and the start's own refusal reaches the reader. The command here
// cannot resolve, so nothing is spawned and the sentence names it.
func TestAgentActivationRunsTheDeclaredCommand(t *testing.T) {
	s, err := newServer(t.TempDir())
	if err != nil {
		t.Fatalf("newServer: %v", err)
	}
	writeFixture(t, s.root, ".sdt.yaml", "agent:\n  command: [\"ghost-agent-not-on-path\"]\n")
	enableTestAgent(s, "127.0.0.1")
	ts := httptest.NewServer(s.mux())
	t.Cleanup(ts.Close)

	response := post(t, ts, agentActivatePath, "", ts.URL)
	if response.StatusCode != http.StatusBadGateway {
		t.Fatalf("an unresolvable command answered %d, want 502", response.StatusCode)
	}
	refusal, err := readBody(response)
	if err != nil {
		t.Fatalf("body: %v", err)
	}
	if !strings.Contains(refusal, "ghost-agent-not-on-path") {
		t.Fatalf("the refusal must name the command, got %q", refusal)
	}

	state := getState(t, ts)
	if len(state.Command) != 1 || state.Command[0] != "ghost-agent-not-on-path" {
		t.Fatalf("the state must carry the command the project declared, got %v", state.Command)
	}
	if state.Activated {
		t.Fatal("a start that could not resolve must leave the bridge inert")
	}
}

// The stop a reader asks for leaves the bridge inert and able to start again, rather than
// closed for good: deactivate is a stop, not a shutdown.
func TestAgentDeactivateStopsTheAgentOnPurpose(t *testing.T) {
	s, ts := newAgentViewer(t)
	agent := acptest.NewAgent(t, acptest.Streams("hello"))
	activateOnSocket(t, s, agent.Path())
	if !s.agent.Activated() {
		t.Fatal("the test's own setup must leave a live agent")
	}

	response := post(t, ts, agentDeactivatePath, "", ts.URL)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("deactivate answered %d", response.StatusCode)
	}
	state := getState(t, ts)
	if state.Activated || state.Connected {
		t.Fatalf("a stopped bridge is inert, the state says %+v", state)
	}
	if state.Status != string(acpbridge.StatusStopped) {
		t.Fatalf("a stop somebody asked for is a stopped state, the state says %q", state.Status)
	}
}

// The stream refuses before activation and for a foreign origin, and so does the
// command endpoint.
func TestAgentStreamAndCommandRefuseBeforeActivationAndCrossOrigin(t *testing.T) {
	s, ts := newAgentViewer(t)
	agent := acptest.NewAgent(t, acptest.Streams("hello"))

	for _, tc := range []struct {
		name   string
		origin string
	}{
		{"a foreign origin", "http://someone-else.test"},
		{"no origin at all", ""},
	} {
		t.Run("stream "+tc.name, func(t *testing.T) {
			if response := openStream(t, ts, tc.origin); response.response.StatusCode != http.StatusForbidden {
				t.Fatalf("the stream answered %d, want 403", response.response.StatusCode)
			}
		})
		t.Run("command "+tc.name, func(t *testing.T) {
			response := post(t, ts, agentCommandPath, `{"type":"cancel"}`, tc.origin)
			if response.StatusCode != http.StatusForbidden {
				t.Fatalf("the command answered %d, want 403", response.StatusCode)
			}
		})
	}

	// Before activation both are refused with the activation reason, not the origin.
	if response := openStream(t, ts, ts.URL); response.response.StatusCode != http.StatusForbidden {
		t.Fatalf("the stream before activation answered %d", response.response.StatusCode)
	}
	if response := command(t, ts, acpbridge.CancelEnvelope{Type: acpbridge.EnvelopeCancel}); response.StatusCode != http.StatusForbidden {
		t.Fatalf("the command before activation answered %d", response.StatusCode)
	}

	activateOnSocket(t, s, agent.Path())
	if !s.agent.Activated() {
		t.Fatal("the bridge is not activated")
	}
	// A command with no stream open yet has no session to reach.
	if response := command(t, ts, acpbridge.CancelEnvelope{Type: acpbridge.EnvelopeCancel}); response.StatusCode != http.StatusConflict {
		t.Fatalf("a command with no stream answered %d, want 409", response.StatusCode)
	}
}

// A turn over the bridge: the prompt goes up as a POST, the thread comes down the
// stream whole.
func TestAgentStreamRelaysAPromptAndTheThread(t *testing.T) {
	s, ts := newAgentViewer(t)
	agent := acptest.NewAgent(t, acptest.Streams("the corpus has 224 analyses"))
	activateOnSocket(t, s, agent.Path())

	stream := openStream(t, ts, ts.URL)
	first := stream.next(t)
	if first.Type != acpbridge.EnvelopeState || first.SessionID == "" {
		t.Fatalf("the first frame is %+v", first)
	}
	if len(first.Thread.Messages) != 0 {
		t.Fatalf("a fresh session carries %d messages", len(first.Thread.Messages))
	}

	response := command(t, ts, acpbridge.PromptEnvelope{
		Type:      acpbridge.EnvelopePrompt,
		Text:      "how big is the corpus?",
		SessionID: first.SessionID,
	})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("the prompt answered %d", response.StatusCode)
	}

	state := stream.nextUntil(t, "holding the agent's answer", func(state acpbridge.StateEnvelope) bool {
		return len(state.Thread.Messages) == 2 && state.Thread.Messages[1].Parts[0].Text == "the corpus has 224 analyses"
	})
	if state.Thread.Messages[0].Role != acpbridge.RoleUser || state.Thread.Messages[0].Parts[0].Text != "how big is the corpus?" {
		t.Fatalf("the user's message is %+v", state.Thread.Messages[0])
	}
	if state.SessionID != first.SessionID {
		t.Fatalf("the stream jumped from session %q to %q", first.SessionID, state.SessionID)
	}
}

func TestViewerRunsSharedScenariosOverDeclaredStdioProcess(t *testing.T) {
	for _, script := range []acpfixture.Script{acpfixture.ScriptThought, acpfixture.ScriptEmpty, acpfixture.ScriptAsk, acpfixture.ScriptPermission, acpfixture.ScriptRoleCollision} {
		t.Run(string(script), func(t *testing.T) {
			t.Setenv("SDT_VIEWER_ACP_FIXTURE_SCRIPT", string(script))
			s, err := newServer(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			writeFixture(t, s.root, ".sdt.yaml", viewerFixtureCommand())
			enableTestAgent(s, "127.0.0.1")
			ts := httptest.NewServer(s.mux())
			t.Cleanup(ts.Close)
			activated := post(t, ts, agentActivatePath, "", ts.URL)
			if activated.StatusCode != http.StatusOK {
				t.Fatalf("activation answered %d", activated.StatusCode)
			}
			stream := openStream(t, ts, ts.URL)
			frame := stream.next(t)
			prompt := acpbridge.PromptEnvelope{Type: acpbridge.EnvelopePrompt, Text: "run fixture", SessionID: frame.SessionID}
			if script == acpfixture.ScriptPermission {
				runViewerPermissionScenario(t, ts, stream, prompt, frame.SessionID)
				return
			}
			response := command(t, ts, prompt)
			if response.StatusCode != http.StatusOK {
				t.Fatalf("prompt returned %d", response.StatusCode)
			}
			if script == acpfixture.ScriptAsk {
				card := stream.nextUntil(t, "carrying the fixture question", func(state acpbridge.StateEnvelope) bool { return findElicitation(state) != nil })
				question := findElicitation(card)
				if question.Mode != acpbridge.ElicitationForm || question.Schema["properties"] == nil {
					t.Fatal("fixture question did not preserve its form schema")
				}
				answer := command(t, ts, acpbridge.ElicitationEnvelope{Type: acpbridge.EnvelopeElicitation, RequestID: question.RequestID, Action: acpbridge.ActionAccept, Content: map[string]any{"mode": "answer"}, SessionID: frame.SessionID})
				if answer.StatusCode != http.StatusOK {
					t.Fatalf("question answer returned %d", answer.StatusCode)
				}
				resolved := stream.nextUntil(t, "recording the fixture answer", func(state acpbridge.StateEnvelope) bool {
					question := findElicitation(state)
					return question != nil && question.Decision == acpbridge.DecisionAccepted
				})
				if findElicitation(resolved).Content["mode"] != "answer" {
					t.Fatal("fixture question did not retain the accepted form values")
				}
				return
			}
			if script == acpfixture.ScriptRoleCollision {
				state := stream.nextUntil(t, "folding the role-collision scenario", func(state acpbridge.StateEnvelope) bool {
					return len(state.Thread.Messages) == 2 && state.Thread.Messages[1].ID == "fixture-collision"
				})
				if state.Thread.Messages[0].Role != acpbridge.RoleUser || state.Thread.Messages[1].Role != acpbridge.RoleUser {
					t.Fatalf("collision changed message roles: %q, %q", state.Thread.Messages[0].Role, state.Thread.Messages[1].Role)
				}
				for _, part := range state.Thread.Messages[1].Parts {
					if strings.Contains(part.Text, "Assistant thought.") || strings.Contains(part.Text, "Assistant text.") {
						t.Fatal("assistant content appeared in a user message")
					}
				}
				return
			}
			state := stream.nextUntil(t, "showing the fixture result", func(state acpbridge.StateEnvelope) bool {
				if script == acpfixture.ScriptEmpty {
					return len(state.Thread.Messages) == 1
				}
				return len(state.Thread.Messages) == 2 && len(state.Thread.Messages[1].Parts) == 2
			})
			if script == acpfixture.ScriptEmpty && len(state.Thread.Messages) != 1 {
				t.Fatalf("empty scenario produced assistant output: %+v", state.Thread.Messages)
			}
			if script == acpfixture.ScriptThought {
				parts := state.Thread.Messages[1].Parts
				if parts[0].Kind != acpbridge.PartThought || parts[0].Text != "Checking the fixture path." || parts[1].Text != "Fixture answer." {
					t.Fatalf("thought/text parts = %+v", parts)
				}
			}
		})
	}
}

func TestAgentActivationRestoresMainAndNewChatDoesNotReplaceBinding(t *testing.T) {
	t.Setenv("SDT_VIEWER_ACP_FIXTURE_SCRIPT", string(acpfixture.ScriptLoadable))
	root := t.TempDir()
	s, err := newServer(root)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, root, ".sdt.yaml", viewerFixtureCommand()+"delegation:\n  agents:\n    - roles: [backend]\n")
	enableTestAgent(s, "127.0.0.1")
	ts := httptest.NewServer(s.mux())
	t.Cleanup(ts.Close)
	first := post(t, ts, agentActivatePath, "", ts.URL)
	if first.StatusCode != http.StatusOK {
		t.Fatalf("initial activation answered %d", first.StatusCode)
	}
	firstState, err := decodeAgentState(first)
	if err != nil {
		t.Fatal(err)
	}
	if firstState.Session != "fixture-session-1" {
		t.Fatalf("initial provider session = %q", firstState.Session)
	}
	if err := s.agent.Close(); err != nil {
		t.Fatal(err)
	}

	restarted, err := newServer(root)
	if err != nil {
		t.Fatal(err)
	}
	enableTestAgent(restarted, "127.0.0.1")
	ts2 := httptest.NewServer(restarted.mux())
	t.Cleanup(func() {
		ts2.Close()
		_ = restarted.agent.Close()
	})
	response := post(t, ts2, agentActivatePath, "", ts2.URL)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("restored activation answered %d", response.StatusCode)
	}
	state, err := decodeAgentState(response)
	if err != nil {
		t.Fatal(err)
	}
	if state.Session != firstState.Session || !strings.Contains(state.Error, "restored") {
		t.Fatalf("restored state = %+v, want the same provider session and restore notice", state)
	}
	session, ok := restarted.agent.Session(state.Session)
	if !ok || restarted.coordinatorChatForSession(session) != "main" {
		t.Fatalf("restored session chat = %q, found %t", restarted.coordinatorChatForSession(session), ok)
	}
	restarted.coordinatorHandoff.mu.Lock()
	handoff := restarted.coordinatorHandoff.bindings[session]
	restarted.coordinatorHandoff.mu.Unlock()
	if handoff == nil || handoff.endpoint == nil || handoff.endpoint.chatID != "main" {
		t.Fatalf("restored tool registration did not keep the main chat: %+v", handoff)
	}
	bindingBeforeNewChat, err := restarted.agentBinding.read()
	if err != nil {
		t.Fatal(err)
	}

	newChat := post(t, ts2, agentNewChatPath, "", ts2.URL)
	if newChat.StatusCode != http.StatusOK {
		t.Fatalf("new chat answered %d", newChat.StatusCode)
	}
	newState, err := decodeAgentState(newChat)
	if err != nil {
		t.Fatal(err)
	}
	newSession, ok := restarted.agent.Session(newState.Session)
	if !ok || restarted.coordinatorChatForSession(newSession) == "main" {
		t.Fatalf("new chat reused the main logical binding: session=%q chat=%q found=%t", newState.Session, restarted.coordinatorChatForSession(newSession), ok)
	}
	binding, err := restarted.agentBinding.read()
	if err != nil || binding != bindingBeforeNewChat {
		t.Fatalf("new chat replaced main binding: %+v, %v", binding, err)
	}
}

func TestAgentActivationReportsUnsupportedAndRefusedRestore(t *testing.T) {
	for _, tc := range []struct {
		name   string
		script acpfixture.Script
	}{
		{name: "unsupported", script: acpfixture.ScriptAnswer},
		{name: "refused", script: acpfixture.ScriptLoadRefuse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("SDT_VIEWER_ACP_FIXTURE_SCRIPT", string(acpfixture.ScriptLoadable))
			root := t.TempDir()
			s, err := newServer(root)
			if err != nil {
				t.Fatal(err)
			}
			writeFixture(t, root, ".sdt.yaml", viewerFixtureCommand())
			enableTestAgent(s, "127.0.0.1")
			firstServer := httptest.NewServer(s.mux())
			first := post(t, firstServer, agentActivatePath, "", firstServer.URL)
			if first.StatusCode != http.StatusOK {
				t.Fatalf("initial activation answered %d", first.StatusCode)
			}
			firstState, err := decodeAgentState(first)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.agent.Close(); err != nil {
				t.Fatal(err)
			}
			firstServer.Close()

			t.Setenv("SDT_VIEWER_ACP_FIXTURE_SCRIPT", string(tc.script))
			restarted, err := newServer(root)
			if err != nil {
				t.Fatal(err)
			}
			enableTestAgent(restarted, "127.0.0.1")
			ts := httptest.NewServer(restarted.mux())
			t.Cleanup(func() {
				ts.Close()
				_ = restarted.agent.Close()
			})
			response := post(t, ts, agentActivatePath, "", ts.URL)
			if response.StatusCode != http.StatusOK {
				t.Fatalf("fallback activation answered %d", response.StatusCode)
			}
			state, err := decodeAgentState(response)
			if err != nil {
				t.Fatal(err)
			}
			if state.Session == firstState.Session || !strings.Contains(state.Error, "could not be put back") {
				t.Fatalf("fallback state = %+v, want a fresh session and missing-history notice", state)
			}
			binding, err := restarted.agentBinding.read()
			if err != nil || binding.ProviderSession != state.Session || binding.Generation != 2 {
				t.Fatalf("fallback binding = %+v, %v", binding, err)
			}
		})
	}
}

func runViewerPermissionScenario(t *testing.T, ts *httptest.Server, stream *streamReader, prompt acpbridge.PromptEnvelope, sessionID string) {
	t.Helper()
	type promptResult struct {
		response *http.Response
		err      error
	}
	finished := make(chan promptResult, 1)
	go func() {
		body, _ := json.Marshal(prompt)
		request, err := http.NewRequest(http.MethodPost, ts.URL+agentCommandPath, bytes.NewReader(body))
		if err == nil {
			request.Header.Set("Origin", ts.URL)
			var response *http.Response
			response, err = ts.Client().Do(request)
			finished <- promptResult{response: response, err: err}
			return
		}
		finished <- promptResult{err: err}
	}()
	card := stream.nextUntil(t, "carrying the fixture permission", func(state acpbridge.StateEnvelope) bool { return findPermission(state) != nil })
	permission := findPermission(card)
	if len(permission.Options) != 2 || permission.Options[0].OptionID != "allow_once" {
		t.Fatalf("fixture permission options = %+v", permission.Options)
	}
	response := command(t, ts, acpbridge.PermissionEnvelope{Type: acpbridge.EnvelopePermission, RequestID: permission.RequestID, OptionID: "reject_once", SessionID: sessionID})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("permission answer returned %d", response.StatusCode)
	}
	select {
	case result := <-finished:
		if result.err != nil {
			t.Fatalf("prompt request: %v", result.err)
		}
		defer result.response.Body.Close()
		if result.response.StatusCode != http.StatusOK {
			t.Fatalf("prompt returned %d", result.response.StatusCode)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("prompt did not finish after the permission answer")
	}
}

// A cancel reaches the agent, and a prompt sent before any stream is refused rather
// than silently dropped.
func TestAgentCommandDeliversCancel(t *testing.T) {
	s, ts := newAgentViewer(t)
	agent := acptest.NewAgent(t, acptest.Streams("hello"))
	activateOnSocket(t, s, agent.Path())

	stream := openStream(t, ts, ts.URL)
	frame := stream.next(t)
	if response := command(t, ts, acpbridge.CancelEnvelope{
		Type:      acpbridge.EnvelopeCancel,
		SessionID: frame.SessionID,
	}); response.StatusCode != http.StatusOK {
		t.Fatalf("the cancel answered %d", response.StatusCode)
	}

	deadline := time.Now().Add(5 * time.Second)
	for !containsMethod(agent.Methods(), "session/cancel") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !containsMethod(agent.Methods(), "session/cancel") {
		t.Fatalf("the agent was asked %v, want a session/cancel", agent.Methods())
	}
}

// modelInUse reads the model a state frame says is in use. It is the field the panel builds its
// own control from, so a test about what the reader sees reads this rather than the wire.
func modelInUse(t *testing.T, state acpbridge.StateEnvelope) string {
	t.Helper()
	for _, raw := range state.Thread.Config {
		var option struct {
			ID           string `json:"id"`
			CurrentValue string `json:"currentValue"`
		}
		if err := json.Unmarshal(raw, &option); err != nil {
			t.Fatalf("a config option in the frame is not the agent's own payload: %v (%s)", err, raw)
		}
		if option.ID == "model" {
			return option.CurrentValue
		}
	}
	t.Fatalf("the frame carries no model option: %v", state.Thread.Config)
	return ""
}

// setRefusingAgent offers a model list at session/new, refuses every set with the agent's own
// sentence — the shape a provider's refusal has — and still answers a turn, so a test can see
// that a refused choice left a usable conversation behind.
func setRefusingAgent(message string) acptest.Handler {
	models := acptest.OffersModels("default/model", "default/model")
	streams := acptest.Streams("the answer")
	return func(agent *acptest.Agent, method string, params json.RawMessage) any {
		switch method {
		case "session/set_config_option":
			return acptest.RPCError{Code: -32602, Message: message}
		case "session/new":
			return models(agent, method, params)
		}
		return streams(agent, method, params)
	}
}

// The reader's choice reaches the session they are reading and the agent's own answer comes
// back on the stream: the control reads the thread, so what it shows is the agent's word rather
// than the value that was asked for.
func TestAgentCommandSetsTheSessionsModel(t *testing.T) {
	s, ts := newAgentViewer(t)
	agent := acptest.NewAgent(t, acptest.OffersModels("openrouter/meta/muse-spark-open",
		"openrouter/meta/muse-spark-open", "opencode/big-pickle"))
	activateOnSocket(t, s, agent.Path())

	stream := openStream(t, ts, ts.URL)
	frame := stream.next(t)
	if got := modelInUse(t, frame); got != "openrouter/meta/muse-spark-open" {
		t.Fatalf("the first frame is on %q, want the model the agent opened with", got)
	}

	response := command(t, ts, acpbridge.ConfigEnvelope{
		Type:      acpbridge.EnvelopeConfig,
		ConfigID:  "model",
		Value:     "opencode/big-pickle",
		SessionID: frame.SessionID,
	})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("the set answered %d", response.StatusCode)
	}
	state := stream.nextUntil(t, "holding the model the agent confirmed", func(state acpbridge.StateEnvelope) bool {
		return modelInUse(t, state) == "opencode/big-pickle"
	})
	if state.SessionID != frame.SessionID {
		t.Fatalf("the stream jumped from session %q to %q", frame.SessionID, state.SessionID)
	}
	if !containsMethod(agent.Methods(), "session/set_config_option") {
		t.Fatalf("the agent was asked %v, want a session/set_config_option", agent.Methods())
	}
}

// A set the agent refuses is a sentence on the answer, not the end of the conversation: the
// reader reads the agent's own words rather than the JSON-RPC envelope they travel in, nothing
// about the thread moves, and the next turn still runs.
func TestAgentCommandReportsARefusedModelAsASentence(t *testing.T) {
	s, ts := newAgentViewer(t)
	agent := acptest.NewAgent(t, setRefusingAgent("the provider has no such model"))
	activateOnSocket(t, s, agent.Path())

	stream := openStream(t, ts, ts.URL)
	frame := stream.next(t)

	response := command(t, ts, acpbridge.ConfigEnvelope{
		Type:      acpbridge.EnvelopeConfig,
		ConfigID:  "model",
		Value:     "openrouter/no-such-model",
		SessionID: frame.SessionID,
	})
	if response.StatusCode != http.StatusBadGateway {
		t.Fatalf("a refused set answered %d, want the upstream refusal reported as such", response.StatusCode)
	}
	sentence, err := readBody(response)
	if err != nil {
		t.Fatalf("body: %v", err)
	}
	if !strings.Contains(sentence, "the provider has no such model") {
		t.Fatalf("the reader must read the agent's own sentence, got %q", sentence)
	}
	if strings.Contains(sentence, "jsonrpc") || strings.Contains(sentence, "-32602") {
		t.Fatalf("the reader must not be handed a JSON-RPC envelope, got %q", sentence)
	}
	if got := modelInUse(t, frame); got != "default/model" {
		t.Fatalf("a refused set moved the thread to %q", got)
	}
	if response := command(t, ts, acpbridge.PromptEnvelope{
		Type:      acpbridge.EnvelopePrompt,
		Text:      "still there?",
		SessionID: frame.SessionID,
	}); response.StatusCode != http.StatusOK {
		t.Fatalf("the conversation must still take a turn, the prompt answered %d", response.StatusCode)
	}
	stream.nextUntil(t, "holding the answer that followed the refused set", func(state acpbridge.StateEnvelope) bool {
		return len(state.Thread.Messages) == 2
	})
}

// One conversation per bridge: a stream joins the session the bridge already holds, so a
// panel that was closed and reopened finds the thread it left instead of a new session.
func TestASecondStreamJoinsTheConversation(t *testing.T) {
	s, ts := newAgentViewer(t)
	agent := acptest.NewAgent(t, acptest.Streams("hello"))
	activateOnSocket(t, s, agent.Path())

	first := openStream(t, ts, ts.URL)
	sessionID := first.next(t).SessionID
	if response := command(t, ts, acpbridge.PromptEnvelope{
		Type:      acpbridge.EnvelopePrompt,
		Text:      "una domanda",
		SessionID: sessionID,
	}); response.StatusCode != http.StatusOK {
		t.Fatalf("the prompt answered %d", response.StatusCode)
	}
	first.nextUntil(t, "the turn to land", func(state acpbridge.StateEnvelope) bool {
		return len(state.Thread.Messages) == 2
	})

	// Reopening the panel: another stream, handed the conversation that is in progress.
	second := openStream(t, ts, ts.URL)
	state := second.next(t)
	if state.SessionID != sessionID {
		t.Fatalf("a reopen opened %q instead of joining %q", state.SessionID, sessionID)
	}
	if len(state.Thread.Messages) != 2 {
		t.Fatalf("the reopened stream carries %d messages, want the thread the reader left",
			len(state.Thread.Messages))
	}
	if got := askedTimes(agent, "session/new"); got != 1 {
		t.Fatalf("the agent was asked session/new %d times, want the one activation opened", got)
	}
	// A command that names nothing reaches the stream's session, which is the
	// single-browser case.
	if response := command(t, ts, acpbridge.CancelEnvelope{Type: acpbridge.EnvelopeCancel}); response.StatusCode != http.StatusOK {
		t.Fatalf("a command with no session id answered %d", response.StatusCode)
	}
}

// A new chat is the reader's one explicit way to start over: a fresh conversation, empty,
// and the one it replaced is over rather than left reachable.
func TestANewChatOpensAFreshConversation(t *testing.T) {
	s, ts := newAgentViewer(t)
	agent := acptest.NewAgent(t, acptest.Streams("hello"))
	activateOnSocket(t, s, agent.Path())

	first := openStream(t, ts, ts.URL)
	previous := first.next(t).SessionID
	if response := command(t, ts, acpbridge.PromptEnvelope{
		Type:      acpbridge.EnvelopePrompt,
		Text:      "una domanda",
		SessionID: previous,
	}); response.StatusCode != http.StatusOK {
		t.Fatalf("the prompt answered %d", response.StatusCode)
	}
	first.nextUntil(t, "the turn to land", func(state acpbridge.StateEnvelope) bool {
		return len(state.Thread.Messages) == 2
	})

	response := post(t, ts, agentNewChatPath, "", ts.URL)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("the new chat answered %d", response.StatusCode)
	}
	var state agentStateResponse
	if err := json.NewDecoder(response.Body).Decode(&state); err != nil {
		t.Fatalf("new chat body: %v", err)
	}
	if state.Session == "" || state.Session == previous {
		t.Fatalf("the new chat reported session %q, want a conversation of its own", state.Session)
	}
	if _, still := s.agent.Session(previous); still {
		t.Fatalf("the replaced conversation %q is still reachable", previous)
	}

	fresh := openStream(t, ts, ts.URL)
	frame := fresh.next(t)
	if frame.SessionID != state.Session {
		t.Fatalf("a stream joined %q, want the conversation the new chat opened (%q)",
			frame.SessionID, state.Session)
	}
	if len(frame.Thread.Messages) != 0 {
		t.Fatalf("a new chat starts with %d messages", len(frame.Thread.Messages))
	}
}

// The new chat is a state-changing POST like every other: the same origin gate and the same
// method gate, and an inert bridge refuses it rather than opening a session nothing can
// answer.
func TestANewChatIsGatedLikeEveryAgentEndpoint(t *testing.T) {
	s, ts := newAgentViewer(t)
	agent := acptest.NewAgent(t, acptest.Streams("hello"))
	activateOnSocket(t, s, agent.Path())

	if response := post(t, ts, agentNewChatPath, "", "http://someone-else.test"); response.StatusCode != http.StatusForbidden {
		t.Fatalf("a foreign origin answered %d, want 403", response.StatusCode)
	}
	request, err := http.NewRequest(http.MethodGet, ts.URL+agentNewChatPath, nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	request.Header.Set("Origin", ts.URL)
	response, err := ts.Client().Do(request)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("a GET answered %d, want 405", response.StatusCode)
	}
	if got := askedTimes(agent, "session/new"); got != 1 {
		t.Fatalf("a refused new chat opened %d sessions, want only the activation's", got-1)
	}
}

// An inert bridge has no conversation to replace, and the refusal says so instead of
// reaching a connection that is not there.
func TestANewChatNeedsAnActivatedBridge(t *testing.T) {
	_, ts := newAgentViewer(t)
	response := post(t, ts, agentNewChatPath, "", ts.URL)
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("an inert bridge answered %d, want 403", response.StatusCode)
	}
}

// The permission relay: the card is resolved in place for the browser, and the
// agent's wait is released with the answer.
func TestAgentPermissionAnswerReleasesTheAgent(t *testing.T) {
	s, ts := newAgentViewer(t)
	agent := acptest.NewAgent(t, acptest.Streams("hello"))
	activateOnSocket(t, s, agent.Path())

	stream := openStream(t, ts, ts.URL)
	sessionID := stream.next(t).SessionID

	// What the agent does when it needs the user: it asks, and it waits.
	answered := make(chan string, 1)
	go func() {
		optionID, err := s.agent.Permissions().Ask(context.Background(), acpbridge.Permission{
			SessionID:  sessionID,
			ToolCallID: "call-1",
			ToolKind:   "edit",
			Title:      "Write context/notes/x.md",
			Input:      map[string]any{"path": "context/notes/x.md"},
			Options: []acpbridge.PermissionOption{
				{OptionID: "allow_once", Name: "Allow once", Kind: "allow_once"},
				{OptionID: "reject_once", Name: "Reject once", Kind: "reject_once"},
			},
		})
		if err != nil {
			answered <- ""
			return
		}
		answered <- optionID
	}()

	card := stream.nextUntil(t, "carrying the permission card", func(state acpbridge.StateEnvelope) bool {
		return findPermission(state) != nil
	})
	permission := findPermission(card)
	if permission.ToolKind != "edit" || permission.Decision != "" {
		t.Fatalf("the card is %+v", permission)
	}
	if len(permission.Options) != 2 || permission.Options[0].Name != "Allow once" {
		t.Fatalf("the card's options are %+v, want the agent's own", permission.Options)
	}

	response := command(t, ts, acpbridge.PermissionEnvelope{
		Type:      acpbridge.EnvelopePermission,
		RequestID: permission.RequestID,
		OptionID:  "reject_once",
		SessionID: sessionID,
	})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("the answer answered %d", response.StatusCode)
	}
	if got := <-answered; got != "reject_once" {
		t.Fatalf("the agent's wait was released with %q, want the option the browser named", got)
	}
	stream.nextUntil(t, "showing the decision", func(state acpbridge.StateEnvelope) bool {
		resolved := findPermission(state)
		return resolved != nil && resolved.Decision == "reject_once"
	})
}

// The question relay: the card is resolved in place for the browser, and the agent's
// wait is released with the answer and its values.
func TestAgentElicitationAnswerReleasesTheAgent(t *testing.T) {
	s, ts := newAgentViewer(t)
	agent := acptest.NewAgent(t, acptest.Streams("hello"))
	activateOnSocket(t, s, agent.Path())

	stream := openStream(t, ts, ts.URL)
	sessionID := stream.next(t).SessionID

	answered := make(chan acpbridge.ElicitationAnswer, 1)
	go func() {
		answer, err := s.agent.Elicitations().Ask(context.Background(), acpbridge.Elicitation{
			SessionID: sessionID,
			Mode:      acpbridge.ElicitationForm,
			Message:   "Which branch?",
			Schema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"branch": map[string]any{"type": "string"}},
				"required":   []string{"branch"},
			},
		})
		if err != nil {
			answered <- acpbridge.ElicitationAnswer{Action: acpbridge.ActionCancel}
			return
		}
		answered <- answer
	}()

	card := stream.nextUntil(t, "carrying the question", func(state acpbridge.StateEnvelope) bool {
		return findElicitation(state) != nil
	})
	question := findElicitation(card)
	if question.Mode != acpbridge.ElicitationForm || question.Decision != "" {
		t.Fatalf("the question is %+v", question)
	}

	response := command(t, ts, acpbridge.ElicitationEnvelope{
		Type:      acpbridge.EnvelopeElicitation,
		RequestID: question.RequestID,
		Action:    acpbridge.ActionAccept,
		Content:   map[string]any{"branch": "main"},
		SessionID: sessionID,
	})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("the answer answered %d", response.StatusCode)
	}
	answer := <-answered
	if answer.Action != acpbridge.ActionAccept || answer.Content["branch"] != "main" {
		t.Fatalf("the agent's wait was released with %+v", answer)
	}
	stream.nextUntil(t, "showing the decision", func(state acpbridge.StateEnvelope) bool {
		resolved := findElicitation(state)
		return resolved != nil && resolved.Decision == acpbridge.DecisionAccepted
	})
}

// findElicitation returns the first question of a thread.
func findElicitation(state acpbridge.StateEnvelope) *acpbridge.Elicitation {
	for _, message := range state.Thread.Messages {
		for _, part := range message.Parts {
			if part.Elicitation != nil {
				return part.Elicitation
			}
		}
	}
	return nil
}

// Deactivate returns the server to inert and ends the open streams.
func TestAgentDeactivateReturnsToInert(t *testing.T) {
	s, ts := newAgentViewer(t)
	agent := acptest.NewAgent(t, acptest.Streams("hello"))
	activateOnSocket(t, s, agent.Path())

	stream := openStream(t, ts, ts.URL)
	stream.next(t)

	if response := post(t, ts, agentDeactivatePath, "", ts.URL); response.StatusCode != http.StatusOK {
		t.Fatalf("deactivate answered %d", response.StatusCode)
	}
	if s.agent.Activated() {
		t.Fatal("the bridge is still activated")
	}
	// The stream is ended rather than left showing a dead thread: drain it, skipping
	// the keep-alive comments SSE carries, and it has to stop without another state.
	ended := make(chan bool, 1)
	go func() {
		for stream.scanner.Scan() {
			line := stream.scanner.Text()
			// A final posture frame is the report, not a live thread: deactivation
			// is a change, so the stream says `stopped` and then ends.
			if strings.HasPrefix(line, "data: ") && !strings.Contains(line, `"type":"status"`) {
				ended <- false
				return
			}
		}
		ended <- true
	}()
	select {
	case closed := <-ended:
		if !closed {
			t.Fatal("the stream kept feeding after deactivate")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the stream was not ended by deactivate")
	}

	// And it can be activated again: the panel's own loop.
	activateOnSocket(t, s, agent.Path())
	if !s.agent.Activated() {
		t.Fatal("the bridge did not come back")
	}
	reopened := openStream(t, ts, ts.URL)
	if reopened.response.StatusCode != http.StatusOK {
		t.Fatalf("the stream after reactivation answered %d", reopened.response.StatusCode)
	}
}

// A non-loopback bind disables the surface, as decision 0027 disables document
// editing, and says so. The explanatory read keeps the same gate as every other
// agent endpoint: the sentence reaches the viewer's own page, and a foreign,
// malformed, empty or mismatched request learns nothing of the posture, the
// declaration or the reason.
func TestAgentSurfaceIsDisabledOffLoopback(t *testing.T) {
	s, err := newServer(t.TempDir())
	if err != nil {
		t.Fatalf("newServer: %v", err)
	}
	enableTestAgent(s, "0.0.0.0")
	ts := httptest.NewServer(s.mux())
	t.Cleanup(ts.Close)

	// The viewer's own page reads why the surface is off, and the declaration is
	// still absent because the disabled bind never loaded it.
	response := stateRequest(t, ts, ts.URL, "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("a disabled surface answered state with %d", response.StatusCode)
	}
	var state agentStateResponse
	if err := json.NewDecoder(response.Body).Decode(&state); err != nil {
		t.Fatalf("state body: %v", err)
	}
	if state.Error != errAgentDisabled {
		t.Fatalf("a disabled surface reported %+v", state)
	}
	if len(state.Command) != 0 {
		t.Fatalf("a disabled surface must not carry a declared argv, got %v", state.Command)
	}

	// A browser may omit Origin on a same-origin request; the fetch marker is the
	// proof the gate accepts in its place, and it still reaches the sentence.
	if response := stateRequest(t, ts, "", "same-origin"); response.StatusCode != http.StatusOK {
		t.Fatalf("a same-origin fetch with no Origin answered %d, want 200", response.StatusCode)
	}

	// The disabled bind is no exception to the gate: a request that is not the
	// viewer's own origin is refused, and the refusal carries neither the reason nor
	// the declaration.
	refused := []struct {
		name   string
		host   string
		origin string
		site   string
	}{
		{"a foreign origin", "127.0.0.1:8791", "http://someone-else.test", ""},
		{"no origin at all", "127.0.0.1:8791", "", ""},
		{"no origin, a cross-site fetch", "127.0.0.1:8791", "", "cross-site"},
		{"a matching origin but a cross-site marker", "127.0.0.1:8791", "http://127.0.0.1:8791", "cross-site"},
		{"a foreign host with a matching origin", "evil.example:8791", "http://evil.example:8791", ""},
		{"a foreign host with the viewer's origin", "evil.example:8791", "http://127.0.0.1:8791", ""},
		{"a foreign host with a same-origin marker", "evil.example:8791", "", "same-origin"},
		{"an empty host with a same-origin marker", "", "", "same-origin"},
		{"the wildcard host", "0.0.0.0:8791", "http://0.0.0.0:8791", ""},
		{"a malformed host", "]", "", "same-origin"},
		{"an empty bracket pair", "[]", "", "same-origin"},
	}
	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, agentStatePath, nil)
			request.Host = tc.host
			if tc.origin != "" {
				request.Header.Set("Origin", tc.origin)
			}
			if tc.site != "" {
				request.Header.Set("Sec-Fetch-Site", tc.site)
			}
			recorder := httptest.NewRecorder()
			s.mux().ServeHTTP(recorder, request)
			if recorder.Code != http.StatusForbidden {
				t.Fatalf("a disabled surface answered state with %d, want 403", recorder.Code)
			}
			var refusal errResponse
			if err := json.Unmarshal(recorder.Body.Bytes(), &refusal); err != nil {
				t.Fatalf("refusal body: %v", err)
			}
			if refusal.Error != errAgentOrigin {
				t.Fatalf("a disabled surface refused with %q, want %q", refusal.Error, errAgentOrigin)
			}
			if body := recorder.Body.String(); strings.Contains(body, errAgentDisabled) || strings.Contains(body, "command") {
				t.Fatalf("a refused state leaked the reason or the declaration: %s", body)
			}
		})
	}

	if refused := post(t, ts, agentActivatePath, "", ts.URL); refused.StatusCode != http.StatusForbidden {
		t.Fatalf("a disabled surface answered an activation with %d", refused.StatusCode)
	}
	if stream := openStream(t, ts, ts.URL); stream.response.StatusCode != http.StatusForbidden {
		t.Fatalf("a disabled surface answered a stream with %d", stream.response.StatusCode)
	}
}

// An empty bind host is the address every interface, so the bridge stays off
// there exactly as it does for any other non-loopback bind.
func TestAgentSurfaceIsDisabledOnAnAllInterfacesBindHost(t *testing.T) {
	s, err := newServer(t.TempDir())
	if err != nil {
		t.Fatalf("newServer: %v", err)
	}
	enableTestAgent(s, "")
	if s.agentReason == "" {
		t.Fatal("an empty bind host listens on every interface and must disable the bridge")
	}
	ts := httptest.NewServer(s.mux())
	t.Cleanup(ts.Close)
	// The gate holds on this bind too: a bare client is not the viewer's own page.
	if response := stateRequest(t, ts, "", ""); response.StatusCode != http.StatusForbidden {
		t.Fatalf("a disabled surface answered a bare state read with %d", response.StatusCode)
	}
	if stream := openStream(t, ts, ts.URL); stream.response.StatusCode != http.StatusForbidden {
		t.Fatalf("a disabled surface answered a stream with %d", stream.response.StatusCode)
	}
}

// Malformed input is refused one request at a time, and a refusal is never fatal.
func TestAgentEndpointsRefuseMalformedInput(t *testing.T) {
	s, ts := newAgentViewer(t)
	agent := acptest.NewAgent(t, acptest.Streams("hello"))

	if response := post(t, ts, agentActivatePath, "{", ts.URL); response.StatusCode != http.StatusBadRequest {
		t.Fatalf("a malformed activation body answered %d", response.StatusCode)
	}
	request, err := http.NewRequest(http.MethodGet, ts.URL+agentActivatePath, nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	request.Header.Set("Origin", ts.URL)
	response, err := ts.Client().Do(request)
	if err != nil {
		t.Fatalf("get activation: %v", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("a GET activation answered %d", response.StatusCode)
	}

	activateOnSocket(t, s, agent.Path())
	stream := openStream(t, ts, ts.URL)
	stream.next(t)

	if response := post(t, ts, agentCommandPath, "not an envelope", ts.URL); response.StatusCode != http.StatusBadRequest {
		t.Fatalf("a garbage command answered %d", response.StatusCode)
	}
	if response := post(t, ts, agentCommandPath, `{"type":"something-else"}`, ts.URL); response.StatusCode != http.StatusBadRequest {
		t.Fatalf("an unknown command kind answered %d", response.StatusCode)
	}

	// The conversation is still there: a prompt after the refusals still streams.
	if response := command(t, ts, acpbridge.PromptEnvelope{Type: acpbridge.EnvelopePrompt, Text: "still there?"}); response.StatusCode != http.StatusOK {
		t.Fatalf("the prompt after the refusals answered %d", response.StatusCode)
	}
	stream.nextUntil(t, "holding the answer after the refusals", func(state acpbridge.StateEnvelope) bool {
		return len(state.Thread.Messages) == 2
	})
}

// The small helpers, each branch, because a wrong map from a typed error to a
// sentence is a wrong sentence to the user.
func TestAgentHelperBranches(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"no configured command", acpbridge.ErrNoCommand, errAgentNoCommand},
		{"a refused dial target", acpbridge.ErrDialTarget, errAgentPath},
		{"an unreachable agent", acpbridge.ErrUnreachable, errAgentUnreachable},
		{"a future protocol version", acpbridge.ErrProtocolVersion, errAgentVersion},
		{"a failed handshake", acpbridge.ErrHandshake, errAgentHandshake},
	}
	for _, tc := range cases {
		if got := activationMessage(tc.err); got != tc.want {
			t.Fatalf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}

	// The newest state wins when the writer has not taken the previous one: the
	// payload is the whole thread, so the older state is redundant, not lost.
	out := make(chan []byte, 1)
	pushLatest(out, []byte("first"))
	pushLatest(out, []byte("second"))
	if got := string(<-out); got != "second" {
		t.Fatalf("the writer would send %q", got)
	}
}

// findPermission returns the first permission card of a thread.
func findPermission(state acpbridge.StateEnvelope) *acpbridge.Permission {
	for _, message := range state.Thread.Messages {
		for _, part := range message.Parts {
			if part.Permission != nil {
				return part.Permission
			}
		}
	}
	return nil
}

func containsMethod(methods []string, method string) bool {
	for _, asked := range methods {
		if asked == method {
			return true
		}
	}
	return false
}

func readBody(response *http.Response) (string, error) {
	defer func() { _ = response.Body.Close() }()
	var payload struct {
		Error string `json:"error"`
	}
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		return "", err
	}
	return payload.Error, nil
}

// A browser may leave Origin off a same-origin request; the one header a page cannot
// forge is what decides, and a cross-site fetch marker is refused whatever the Origin
// says.
func TestAgentOriginRule(t *testing.T) {
	const loopback = "127.0.0.1:8791"
	cases := []struct {
		name   string
		host   string
		origin string
		site   string
		want   bool
	}{
		{"the viewer's own origin", loopback, "http://127.0.0.1:8791", "", true},
		{"a foreign origin", loopback, "http://someone-else.test", "", false},
		{"no origin, a same-origin fetch", loopback, "", "same-origin", true},
		{"no origin at all", loopback, "", "", false},
		{"no origin, a cross-site fetch", loopback, "", "cross-site", false},
		{"matching origin but a cross-site marker", loopback, "http://127.0.0.1:8791", "cross-site", false},
		{"a URL scheme that is not http", loopback, "ftp://127.0.0.1:8791", "", false},
		// r.Host is client-controlled. A foreign Host with a matching Origin, or
		// with an unforgeable-looking same-origin marker, is exactly what a
		// DNS-rebound page sends; it must not pass as the viewer's own origin.
		{"foreign host, matching foreign origin", "evil.example:8791", "http://evil.example:8791", "", false},
		{"foreign host, own origin", "evil.example:8791", "http://127.0.0.1:8791", "", false},
		{"foreign host, same-origin site marker", "evil.example:8791", "", "same-origin", false},
		{"foreign host, no origin", "evil.example:8791", "", "", false},
		{"empty host, same-origin site marker", "", "", "same-origin", false},
		{"a lone bracket as host", "]", "", "same-origin", false},
		{"an empty bracket pair as host", "[]", "", "same-origin", false},
		{"ipv6 loopback host, own origin", "[::1]:8791", "http://[::1]:8791", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/api/agent/command", nil)
			request.Host = tc.host
			if tc.origin != "" {
				request.Header.Set("Origin", tc.origin)
			}
			if tc.site != "" {
				request.Header.Set("Sec-Fetch-Site", tc.site)
			}
			if got := agentOrigin(request); got != tc.want {
				t.Fatalf("agentOrigin = %v, want %v", got, tc.want)
			}
		})
	}
}

// getState reads the state endpoint with the origin a browser sends. The endpoint is
// gated like every other agent endpoint, so a bare client is refused.
func getState(t *testing.T, ts *httptest.Server) agentStateResponse {
	t.Helper()
	response := stateRequest(t, ts, ts.URL, "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("state answered %d", response.StatusCode)
	}
	var state agentStateResponse
	if err := json.NewDecoder(response.Body).Decode(&state); err != nil {
		t.Fatalf("state body: %v", err)
	}
	return state
}

func decodeAgentState(response *http.Response) (agentStateResponse, error) {
	defer response.Body.Close()
	var state agentStateResponse
	err := json.NewDecoder(response.Body).Decode(&state)
	return state, err
}

// stateRequest reads the state endpoint with the headers a browser may send.
func stateRequest(t *testing.T, ts *httptest.Server, origin, site string) *http.Response {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, ts.URL+agentStatePath, nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if origin != "" {
		request.Header.Set("Origin", origin)
	}
	if site != "" {
		request.Header.Set("Sec-Fetch-Site", site)
	}
	response, err := ts.Client().Do(request)
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	t.Cleanup(func() { _ = response.Body.Close() })
	return response
}

// TestAgentStatusFrameReachesEveryStream is the fan-out gate: one posture change
// becomes one frame on each open stream, built from the same state the endpoint
// reports.
func TestAgentStatusFrameReachesEveryStream(t *testing.T) {
	s, ts := newAgentViewer(t)
	agent := acptest.NewAgent(t, acptest.Streams("hello"))
	activateOnSocket(t, s, agent.Path())

	first := openStream(t, ts, ts.URL)
	first.next(t)
	second := openStream(t, ts, ts.URL)
	second.next(t)

	s.broadcastAgentStatus(acpbridge.Posture{Status: acpbridge.StatusActive, SessionID: "sess-1", Error: "could not reattach"})

	for name, stream := range map[string]*streamReader{"first": first, "second": second} {
		if frame := stream.nextFrame(t, "the posture frame"); !strings.Contains(string(frame), `"type":"status"`) {
			t.Errorf("%s stream got %q, want a status frame", name, frame)
		}
	}
}
