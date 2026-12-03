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
	Mode      string           `json:"mode,omitempty"`
}

const (
	CoordinatorBrokerRunning    = "running"
	CoordinatorBrokerStopped    = "stopped"
	CoordinatorBrokerUnknown    = "unknown"
	CoordinatorBrokerManual     = "manual"
	CoordinatorBrokerSupervised = "supervised"
)

type CoordinatorBrokerHealth struct {
	Status    string    `json:"status"`
	Mode      string    `json:"mode,omitempty"`
	StartedAt time.Time `json:"started_at,omitempty"`
}

// ReadCoordinatorBrokerHealth is a read-only tri-state view: an absent owner is
// stopped, a verified process is running, and any inspection failure is unknown.
func (s *Store) ReadCoordinatorBrokerHealth() CoordinatorBrokerHealth {
	state, err := s.ReadCoordinatorBrokerState()
	if err != nil {
		return CoordinatorBrokerHealth{Status: CoordinatorBrokerUnknown}
	}
	health := CoordinatorBrokerHealth{Status: CoordinatorBrokerStopped, Mode: state.Mode, StartedAt: state.StartedAt}
	if state.Worker == nil {
		return health
	}
	if health.Mode == "" {
		health.Mode = CoordinatorBrokerManual
	}
	running, err := InspectWorker(*state.Worker)
	if err != nil {
		health.Status = CoordinatorBrokerUnknown
		return health
	}
	if running {
		health.Status = CoordinatorBrokerRunning
	}
	return health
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
