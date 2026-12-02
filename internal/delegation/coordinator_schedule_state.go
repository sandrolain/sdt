package delegation

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// CoordinatorScheduleState is stored apart from ready events. Cursors advance
// only after their deterministic occurrence event has been durably enqueued.
type CoordinatorScheduleState struct {
	Cursors map[string]time.Time `json:"cursors,omitempty"`
}

func (s *Store) ReadCoordinatorScheduleState() (CoordinatorScheduleState, error) {
	data, err := os.ReadFile(filepath.Join(s.root, "coordinator-schedules.json"))
	if os.IsNotExist(err) {
		return CoordinatorScheduleState{Cursors: map[string]time.Time{}}, nil
	}
	if err != nil {
		return CoordinatorScheduleState{}, err
	}
	var state CoordinatorScheduleState
	if err := json.Unmarshal(data, &state); err != nil {
		return CoordinatorScheduleState{}, err
	}
	if state.Cursors == nil {
		state.Cursors = map[string]time.Time{}
	}
	return state, nil
}

func (s *Store) WriteCoordinatorScheduleState(state CoordinatorScheduleState) error {
	return s.WithLock("coordinator-schedules", func() error {
		if state.Cursors == nil {
			state.Cursors = map[string]time.Time{}
		}
		if err := os.MkdirAll(s.root, 0o700); err != nil {
			return err
		}
		data, err := json.Marshal(state)
		if err != nil {
			return err
		}
		return atomicWrite(filepath.Join(s.root, "coordinator-schedules.json"), append(data, '\n'))
	})
}
