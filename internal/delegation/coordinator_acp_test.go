package delegation

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestACPCoordinatorReconstructionIncludesTaskEventsAndReports(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SetCoordinatorConversation(CoordinatorConversation{ID: "conversation"}); err != nil {
		t.Fatal(err)
	}
	event := CoordinatorEvent{
		ID: "task-event", Kind: CoordinatorEventTaskTransition, ConversationID: "conversation",
		WorkID: "task1", Revision: 3,
		Payload: json.RawMessage(`{"event":"completed","status":"completed","summary":"Worker delivered the result"}`),
	}
	if err := store.EnqueueCoordinatorEvent(event); err != nil {
		t.Fatal(err)
	}
	claimed, err := store.ClaimCoordinatorEvent(event.ID, "test", time.Now(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.RecordCoordinatorDelivery(CoordinatorDelivery{
		ID: "task-report", ConversationID: "conversation", EventID: event.ID,
		Kind: "report", Content: "The result is ready for review.",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.AcknowledgeCoordinatorEvent(event.ID, claimed.ClaimGeneration, time.Now()); err != nil {
		t.Fatal(err)
	}
	decision := CoordinatorEvent{
		ID: "decision-event", Kind: CoordinatorEventUserMessage, ConversationID: "conversation",
		Payload: json.RawMessage(`{"text":"User decision: approve","decision":"approve","approved_work_id":"work1","approved_role":"backend","approved_brief":"Frozen objective","approved_plan":"plan.md","approved_phase":"Phase 1","approved_roles":["backend"],"approved_capabilities":["file-write"]}`),
	}
	if err := store.EnqueueCoordinatorEvent(decision); err != nil {
		t.Fatal(err)
	}
	claimedDecision, err := store.ClaimCoordinatorEvent(decision.ID, "test", time.Now(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AcknowledgeCoordinatorEvent(decision.ID, claimedDecision.ClaimGeneration, time.Now()); err != nil {
		t.Fatal(err)
	}
	prompt, err := (ACPCoordinatorTurn{Store: store}).reconstructPrompt("current request")
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{
		"Task event: task=task1 revision=3", "Worker delivered the result",
		"Coordinator (report): The result is ready for review.",
		`Approved action snapshot: {"work_id":"work1","role":"backend","brief":"Frozen objective","plan":"plan.md","phase":"Phase 1","roles":["backend"],"capabilities":["file-write"]}`,
		"Current coordinator turn:\ncurrent request",
	} {
		if !strings.Contains(prompt, expected) {
			t.Fatalf("reconstructed prompt omitted %q: %s", expected, prompt)
		}
	}
}
