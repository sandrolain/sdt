//go:build unix

package delegation

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTaskMessagesAppendFilterAndRejectInvalidParticipants(t *testing.T) {
	store := NewStore(t.TempDir())
	task := Task{
		ID: "message-task", Role: "backend", RequiredCapabilities: []string{"file-read"},
		ConfigSnapshot: []byte(`{"agents":[{"name":"copilot","roles":["backend"],"capabilities":["file-read"]},{"name":"other","roles":["qa"],"capabilities":["file-read"]}]}`),
		Attempts:       []Attempt{{Agent: "opencode"}},
	}
	if err := store.Create(task); err != nil {
		t.Fatal(err)
	}
	for _, message := range [][3]string{{"principal", "copilot", "coordinate this review"}, {"opencode", "principal", "the patch is ready"}} {
		if _, err := store.SendMessage(task.ID, message[0], message[1], message[2], ""); err != nil {
			t.Fatal(err)
		}
	}
	all, err := store.ListMessages(task.ID, "")
	if err != nil || len(all) != 2 || all[0].Sequence != 1 || all[1].Sequence != 2 {
		t.Fatalf("all messages = %#v, %v", all, err)
	}
	filtered, err := store.ListMessages(task.ID, "copilot")
	if err != nil || len(filtered) != 1 || filtered[0].To != "copilot" || filtered[0].Status != TaskMessageQueued {
		t.Fatalf("filtered messages = %#v, %v", filtered, err)
	}
	if err := store.SetMessageStatus(task.ID, filtered[0].Sequence, TaskMessageDelivered, "acp-subagent-session", "subagent:message-task:attempt-1:acp-subagent-session", ""); err != nil {
		t.Fatal(err)
	}
	updated, err := store.ListMessages(task.ID, "copilot")
	if err != nil || len(updated) != 1 || updated[0].Status != TaskMessageDelivered || updated[0].SessionID != "acp-subagent-session" || updated[0].SessionIdentity != "subagent:message-task:attempt-1:acp-subagent-session" {
		t.Fatalf("delivered message = %#v, %v", updated, err)
	}
	if err := store.SetMessageStatus(task.ID, filtered[0].Sequence, TaskMessageFailed, "", "", "late failure"); err == nil {
		t.Fatal("allowed a terminal message delivery result to change")
	}
	for _, tc := range []struct{ from, to, text string }{
		{"", "principal", "text"}, {"principal", "", "text"}, {"principal", "copilot", " "},
		{"principal\nadmin", "copilot", "text"}, {"principal", "copilot", string(make([]byte, (32<<10)+1))},
	} {
		if _, err := store.SendMessage(task.ID, tc.from, tc.to, tc.text, ""); err == nil {
			t.Fatalf("accepted invalid message: %#v", tc)
		}
	}
	if _, err := store.SendMessage(task.ID, "principal", "other", "not eligible", ""); err == nil {
		t.Fatal("accepted an agent outside the task role and capability set")
	}
	if _, err := store.ListMessages(task.ID, "unknown"); err == nil {
		t.Fatal("listed messages as an unknown participant")
	}
	if _, err := store.ListMessages("../outside", ""); err == nil {
		t.Fatal("accepted an unsafe task ID")
	}
}

func TestTaskMessageRequestIDReturnsReceiptOnRetryAndRejectsChangedContent(t *testing.T) {
	store := NewStore(t.TempDir())
	task := Task{ID: "retry-message", Role: "backend", Attempts: []Attempt{{ID: "attempt-1", Agent: "copilot"}}}
	if err := store.Create(task); err != nil {
		t.Fatal(err)
	}
	first, err := store.SendMessageWithID(task.ID, "request-1", "principal", "copilot", "Review this", "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.SendMessageWithID(task.ID, "request-1", "principal", "copilot", "Review this", "")
	if err != nil || first.Sequence != second.Sequence || first.RequestID != second.RequestID {
		t.Fatalf("retry returned a different message receipt: first=%+v second=%+v err=%v", first, second, err)
	}
	if _, err := store.SendMessageWithID(task.ID, "request-1", "principal", "copilot", "Changed content", ""); err == nil {
		t.Fatal("accepted request ID reuse with different message content")
	}
}

func TestTaskMessagesValidateArtifactsAndConfineStorage(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.Create(Task{ID: "artifact-task", Role: "reviewer"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Update("artifact-task", "artifact", "artifact retained", func(task *Task) error {
		task.Artifacts = []Artifact{{Name: "result-attempt-1"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SendMessage("artifact-task", "principal", "principal", "see result", "result-attempt-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SendMessage("artifact-task", "principal", "principal", "missing", "missing"); err == nil {
		t.Fatal("accepted an artifact not retained by the task")
	}
	for _, artifact := range []string{"../escape", "bad\nname", string(make([]byte, 1025))} {
		if _, err := store.SendMessage("artifact-task", "principal", "principal", "invalid artifact", artifact); err == nil {
			t.Fatalf("accepted artifact name %q", artifact)
		}
	}
	messagePath := filepath.Join(store.Root(), "tasks", "artifact-task", "messages.jsonl")
	info, err := os.Stat(messagePath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("message mode = %o, want 600", info.Mode().Perm())
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.Symlink(outside, filepath.Join(store.Root(), "tasks", "artifact-task", "messages.jsonl-link")); err != nil {
		t.Fatal(err)
	}
	if _, err := store.openTaskRelative(filepath.Join("tasks", "artifact-task", "..", "..", "..", "escape"), os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		t.Fatal("accepted a path escaping task storage")
	}
	if _, err := store.openTaskRelative(filepath.Join("tasks", "artifact-task", "messages.jsonl-link"), os.O_RDONLY, 0); err == nil {
		t.Fatal("followed a symlink in task storage")
	}
}
