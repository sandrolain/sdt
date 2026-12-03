package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sandrolain/sdt/internal/acpbridge"
	"github.com/sandrolain/sdt/internal/acpfixture"
	"github.com/sandrolain/sdt/internal/delegation"
)

func TestCoordinatorReporterRequiresQualifiedOptIn(t *testing.T) {
	program := filepath.Join(t.TempDir(), "copilot")
	if err := os.WriteFile(program, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	command := []string{program, "--acp"}
	got, ok := coordinatorReporterCommand(coordinatorReportProfile, command, "")
	want := []string{program, "--acp", "--available-tools=sdt-no-tools-probe", "--disable-builtin-mcps", "--no-custom-instructions"}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("restricted command = %v, %t", got, ok)
	}
	for _, trial := range []struct {
		profile string
		args    []string
	}{
		{"", command},
		{"unqualified-version", command},
		{coordinatorReportProfile, append(command, "--allow-all")},
		{coordinatorReportProfile, []string{program, "not-acp"}},
	} {
		if argv, ok := coordinatorReporterCommand(trial.profile, trial.args, ""); ok {
			t.Fatalf("accepted unqualified configuration: %v", argv)
		}
	}
}

func TestCoordinatorReporterVersionCompatibility(t *testing.T) {
	cases := []struct {
		name    string
		output  string
		support bool
	}{
		{"minimum supported patch", "GitHub Copilot CLI 1.0.118\n", true},
		{"newer patch", "GitHub Copilot CLI 1.0.119.\n", true},
		{"later patch", "GitHub Copilot CLI 1.0.999\n", true},
		{"older patch", "GitHub Copilot CLI 1.0.117\n", false},
		{"newer minor", "GitHub Copilot CLI 1.1.0\n", false},
		{"newer major", "GitHub Copilot CLI 2.0.0\n", false},
		{"prerelease", "GitHub Copilot CLI 1.0.119-rc1\n", false},
		{"unrecognized output", "Copilot version 1.0.119\n", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := coordinatorReporterVersionSupported([]byte(tc.output)); got != tc.support {
				t.Fatalf("supported(%q) = %t, want %t", tc.output, got, tc.support)
			}
		})
	}
}

func TestCoordinatorReporterModelIsIndependentOfInteractiveModel(t *testing.T) {
	// The report process selects MAI itself; the user's chat may keep its own model.
	if coordinatorReportModel != "mai-code-2-flash" {
		t.Fatalf("restricted report model = %q", coordinatorReportModel)
	}
	if got := (viewerConfig{Agent: viewerAgentConfig{Models: []string{"gpt-6-luna"}}}).agentModels(); !reflect.DeepEqual(got, []string{"gpt-6-luna"}) {
		t.Fatalf("interactive models changed with reporting enabled: %v", got)
	}
}

func TestCoordinatorReportFactNeverIncludesTaskOutput(t *testing.T) {
	event := delegation.CoordinatorEvent{
		ID: "event", Kind: delegation.CoordinatorEventTaskTransition, WorkID: "task-1",
		Payload: json.RawMessage(`{"event":"result_ready","summary":"private task output"}`),
	}
	delivery := delegation.CoordinatorDelivery{EventID: event.ID, Kind: "report", Content: "private delivery content"}
	fact, ok := coordinatorReportFact(delivery, []delegation.CoordinatorEvent{event})
	if !ok || fact != `Coordinator task "task-1" has a result ready for review.` {
		t.Fatalf("notification fact = %q, %t", fact, ok)
	}
	event.Payload = json.RawMessage(`{"event":"created","status":"result_ready"}`)
	if _, ok := coordinatorReportFact(delivery, []delegation.CoordinatorEvent{event}); ok {
		t.Fatal("a later task status retroactively made a routine event significant")
	}
}

func TestCoordinatorOutcomeClassificationIsSharedAndUsesCapturedStatus(t *testing.T) {
	cases := []struct {
		event, status string
		want          delegation.CoordinatorOutcome
	}{
		{"principal_failed", "failed", delegation.CoordinatorOutcomeFailed},
		{"result_applied", "completed", delegation.CoordinatorOutcomeCompleted},
		{"attempt_failed", "intervention_required", delegation.CoordinatorOutcomeIntervention},
		{"attempt_failed", "queued", delegation.CoordinatorOutcomeNone},
		{"attempt_failed", "failed", delegation.CoordinatorOutcomeFailed},
		{"progress", "running", delegation.CoordinatorOutcomeNone},
		{"", "cancelled", delegation.CoordinatorOutcomeNone},
	}
	for _, tc := range cases {
		t.Run(tc.event+"/"+tc.status, func(t *testing.T) {
			if got := delegation.ClassifyCoordinatorOutcome(tc.event, tc.status); got != tc.want {
				t.Fatalf("classification = %q, want %q", got, tc.want)
			}
		})
	}
	if fact, ok := coordinatorTaskReportFact("task-1", delegation.ClassifyCoordinatorOutcome("principal_failed", "failed")); !ok || fact != `Coordinator task "task-1" reported a failure.` {
		t.Fatalf("principal failure report = %q, %t", fact, ok)
	}
}

func TestCoordinatorReportIsScopedAndNeverRetriesAnUncertainSubmission(t *testing.T) {
	ctx := context.Background()
	store := delegation.NewStore(t.TempDir())
	conversation := delegation.CoordinatorConversation{ID: "projectbot"}
	if err := store.SetCoordinatorConversation(conversation); err != nil {
		t.Fatal(err)
	}
	for _, chat := range []string{"main", "private"} {
		if err := store.EnqueueCoordinatorEvent(delegation.CoordinatorEvent{
			ID: "event-" + chat, Kind: delegation.CoordinatorEventTaskTransition, WorkID: "task-" + chat,
			ConversationID: conversation.ID, DestinationChatID: chat, Payload: json.RawMessage(`{"event":"result_ready"}`),
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.RecordCoordinatorDelivery(delegation.CoordinatorDelivery{
			ID: "deliver-" + chat, EventID: "event-" + chat, Kind: "report",
			ConversationID: conversation.ID, DestinationChatID: chat, Content: "private task output",
		}); err != nil {
			t.Fatal(err)
		}
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := nextCoordinatorReport(state, "private", time.Now()); !ok || got.ID != "deliver-private" {
		t.Fatalf("wrong chat report selected: %+v", got)
	}
	if _, ok := nextCoordinatorReport(state, "unrelated", time.Now()); ok {
		t.Fatal("unrelated chat found an addressed report")
	}
	calls := 0
	report := func(_ context.Context, fact string) (string, bool, error) {
		calls++
		if strings.Contains(fact, "private") || !strings.Contains(fact, "task-main") {
			t.Fatalf("report leaked data outside its scope: %q", fact)
		}
		return "", true, errors.New("connection ended during submission")
	}
	for _, chat := range []string{"private", "main", "main"} {
		if err := submitCoordinatorReport(ctx, store, "deliver-main", "test-session", "viewer-a", chat, report); err != nil {
			t.Fatal(err)
		}
	}
	state, err = store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || state.Notifications["deliver-main"].Status != delegation.CoordinatorWakeUncertain || state.Deliveries["deliver-main"].Content == "" {
		t.Fatalf("expected one report and intact card: calls=%d, state=%+v", calls, state)
	}
	if err := submitCoordinatorReport(ctx, store, "deliver-private", "test-session", "viewer-b", "private", func(context.Context, string) (string, bool, error) {
		return "Your result is ready.", true, nil
	}); err != nil {
		t.Fatal(err)
	}
	state, err = store.ReadCoordinatorState()
	if err != nil {
		t.Fatal(err)
	}
	if n := state.Notifications["deliver-private"]; n.Status != delegation.CoordinatorWakeSent || n.Report != "Your result is ready." {
		t.Fatalf("assistant report did not survive storage: %+v", n)
	}
}

func TestCoordinatorReporterTextRefusesToolOutput(t *testing.T) {
	const receipt = "testframe"
	messages := []acpbridge.Message{
		{Role: acpbridge.RoleAssistant, Parts: []acpbridge.Part{{Kind: acpbridge.PartText, Text: strings.Repeat("Unframed preamble. ", 100)}}},
		{Role: acpbridge.RoleAssistant, Parts: []acpbridge.Part{
			{Kind: acpbridge.PartThought, Text: "Provider thought"},
			{Kind: acpbridge.PartText, Text: testCoordinatorReportFrame(receipt, "Your task is ready.")},
		}},
	}
	if report, err := coordinatorReporterText(messages, receipt); err != nil || report != "Your task is ready." {
		t.Fatalf("report = %q, %v", report, err)
	}
	messages[0].Parts = append(messages[0].Parts, acpbridge.Part{ToolCall: &acpbridge.ToolCall{Title: "unexpected tool"}})
	if _, err := coordinatorReporterText(messages, receipt); !errors.Is(err, errReportTool) {
		t.Fatalf("report did not refuse unsolicited tool use: %v", err)
	}
}

func testCoordinatorReportFrame(receipt, reply string) string {
	begin, end := coordinatorReportDelimiters(receipt)
	data, _ := json.Marshal(map[string]string{"notification": reply})
	return begin + "\n" + string(data) + "\n" + end
}

func TestCoordinatorReportFrameRequiresBoundedFinalResult(t *testing.T) {
	const receipt = "testframe"
	for _, trial := range []struct {
		name string
		raw  string
	}{
		{"wrong receipt", testCoordinatorReportFrame("other", "Wrong turn.")},
		{"trailing text", testCoordinatorReportFrame(receipt, "Good.") + "\nExtra"},
		{"plain unframed text", "An answer with no frame"},
		{"control character", testCoordinatorReportFrame(receipt, "Good\x1bmalicious")},
		{"over byte limit", testCoordinatorReportFrame(receipt, strings.Repeat("a", coordinatorReportLimit+1))},
		{"invalid UTF-8 before frame", "\xff\n" + testCoordinatorReportFrame(receipt, "Good.")},
	} {
		t.Run(trial.name, func(t *testing.T) {
			if _, err := decodeCoordinatorReport(trial.raw, receipt); !errors.Is(err, errReportReply) {
				t.Fatalf("accepted invalid report frame: %v", err)
			}
		})
	}
	limit := strings.Repeat("à", coordinatorReportLimit/2)
	if report, err := decodeCoordinatorReport(testCoordinatorReportFrame(receipt, limit), receipt); err != nil || report != limit {
		t.Fatalf("valid UTF-8 output at report byte limit: len=%d, err=%v", len(report), err)
	}
}

func TestCoordinatorReporterRunsASeparateACPProcess(t *testing.T) {
	t.Setenv("SDT_VIEWER_ACP_FIXTURE_SCRIPT", string(acpfixture.ScriptModels))
	command := []string{os.Args[0], "-test.run=^TestViewerACPFixtureProcessHelper$"}
	answer, sent, err := runCoordinatorReporter(context.Background(), command, "A result is ready.")
	if !errors.Is(err, errReportReply) || !sent || answer != "" {
		t.Fatalf("separate ACP report = %q, sent=%t, err=%v", answer, sent, err)
	}
	t.Setenv("SDT_VIEWER_ACP_FIXTURE_SCRIPT", string(acpfixture.ScriptRejectModel))
	if _, sent, err := runCoordinatorReporter(context.Background(), command, "A result is ready."); sent || err == nil {
		t.Fatalf("report after model refusal: sent=%t, err=%v", sent, err)
	}
}
