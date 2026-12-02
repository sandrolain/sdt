package delegation

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// CoordinatorBrokerState records the one project-level consumer of durable
// Coordinator events. It is separate from task broker state and from the viewer.
type CoordinatorBrokerState struct {
	Worker    *ProcessIdentity `json:"worker,omitempty"`
	StartedAt time.Time        `json:"started_at,omitempty"`
}

func (s *Store) ReadCoordinatorBrokerState() (CoordinatorBrokerState, error) {
	data, err := os.ReadFile(filepath.Join(s.root, "coordinator-broker.json"))
	if os.IsNotExist(err) {
		return CoordinatorBrokerState{}, nil
	}
	if err != nil {
		return CoordinatorBrokerState{}, err
	}
	var state CoordinatorBrokerState
	if err := json.Unmarshal(data, &state); err != nil {
		return CoordinatorBrokerState{}, fmt.Errorf("decode coordinator broker state: %w", err)
	}
	return state, nil
}

func (s *Store) WriteCoordinatorBrokerState(state CoordinatorBrokerState) error {
	return s.WithLock("coordinator-broker", func() error {
		if err := os.MkdirAll(s.root, 0o700); err != nil {
			return err
		}
		data, err := json.Marshal(state)
		if err != nil {
			return err
		}
		return atomicWrite(filepath.Join(s.root, "coordinator-broker.json"), append(data, '\n'))
	})
}
