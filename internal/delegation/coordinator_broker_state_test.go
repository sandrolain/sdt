package delegation

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadCoordinatorBrokerHealthIsReadOnlyAndTriState(t *testing.T) {
	root := t.TempDir()
	store := NewStore(root)
	if got := store.ReadCoordinatorBrokerHealth(); got.Status != CoordinatorBrokerStopped {
		t.Fatalf("missing broker owner status = %+v, want stopped", got)
	}
	statePath := filepath.Join(store.Root(), "coordinator-broker.json")
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("health read created broker state: %v", err)
	}

	if err := os.MkdirAll(store.Root(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if got := store.ReadCoordinatorBrokerHealth(); got.Status != CoordinatorBrokerUnknown {
		t.Fatalf("invalid broker owner status = %+v, want unknown", got)
	}
	after, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("health read changed invalid broker state")
	}
}
