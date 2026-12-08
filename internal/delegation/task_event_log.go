package delegation

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

const taskEventLogVersion = 1

// TaskEventRecord pairs one durable task event with the project-wide cursor.
type TaskEventRecord struct {
	Cursor uint64     `json:"cursor"`
	TaskID string     `json:"task_id"`
	Event  StateEvent `json:"event"`
}

// TaskEventPage is one bounded replay page and its current cursor.
type TaskEventPage struct {
	After         uint64            `json:"after"`
	Cursor        uint64            `json:"cursor"`
	Next          uint64            `json:"next"`
	HasMore       bool              `json:"has_more"`
	ResetRequired bool              `json:"reset_required,omitempty"`
	Events        []TaskEventRecord `json:"events"`
}

// TaskSnapshot pairs current tasks and inbox with a replay cursor.
type TaskSnapshot struct {
	Cursor uint64      `json:"cursor"`
	Tasks  []Task      `json:"tasks"`
	Inbox  []InboxItem `json:"inbox"`
}

type taskEventLog struct {
	Version      int               `json:"version"`
	Cursor       uint64            `json:"cursor"`
	LastRevision map[string]uint64 `json:"last_revision"`
	Events       []TaskEventRecord `json:"events"`
}

// TaskSnapshot reconciles the durable event log and returns state with its cursor.
func (s *Store) TaskSnapshot() (TaskSnapshot, error) {
	var snapshot TaskSnapshot
	err := s.WithLock("event-log", func() error {
		log, err := s.readTaskEventLog()
		if err != nil {
			return err
		}
		if err := s.syncTaskEventLog(&log); err != nil {
			return err
		}
		tasks, err := s.List()
		if err != nil {
			return err
		}
		snapshot = TaskSnapshot{Cursor: log.Cursor, Tasks: tasks, Inbox: inboxForTasks(tasks)}
		return nil
	})
	return snapshot, err
}

// TaskEventsAfter returns a bounded page after a project event cursor.
func (s *Store) TaskEventsAfter(after uint64, limit int) (TaskEventPage, error) {
	if limit < 1 || limit > 1000 {
		return TaskEventPage{}, fmt.Errorf("event limit must be between 1 and 1000")
	}
	var page TaskEventPage
	err := s.WithLock("event-log", func() error {
		log, err := s.readTaskEventLog()
		if err != nil {
			return err
		}
		if err := s.syncTaskEventLog(&log); err != nil {
			return err
		}
		page = TaskEventPage{After: after, Cursor: log.Cursor, Next: after, Events: []TaskEventRecord{}}
		if after > log.Cursor {
			page.ResetRequired = true
			return nil
		}
		for _, event := range log.Events {
			if event.Cursor <= after {
				continue
			}
			if len(page.Events) == limit {
				page.HasMore = true
				break
			}
			page.Events = append(page.Events, event)
			page.Next = event.Cursor
		}
		return nil
	})
	return page, err
}

func (s *Store) appendTaskEvents(task Task) error {
	return s.WithLock("event-log", func() error {
		log, err := s.readTaskEventLog()
		if err != nil {
			return err
		}
		before := log.Cursor
		if err := appendTaskEvents(&log, task); err != nil {
			return err
		}
		if log.Cursor == before {
			return nil
		}
		return s.writeTaskEventLog(log)
	})
}

func (s *Store) syncTaskEventLog(log *taskEventLog) error {
	tasks, err := s.List()
	if err != nil {
		return err
	}
	changed := false
	for _, task := range tasks {
		before := log.Cursor
		if err := appendTaskEvents(log, task); err != nil {
			return err
		}
		changed = changed || log.Cursor != before
	}
	if !changed {
		return nil
	}
	return s.writeTaskEventLog(*log)
}

func appendTaskEvents(log *taskEventLog, task Task) error {
	if log.Version != taskEventLogVersion {
		return fmt.Errorf("unsupported task event log version %d", log.Version)
	}
	if log.LastRevision == nil {
		log.LastRevision = map[string]uint64{}
	}
	last := log.LastRevision[task.ID]
	for _, event := range task.Events {
		if event.ID <= last {
			continue
		}
		log.Cursor++
		log.Events = append(log.Events, TaskEventRecord{Cursor: log.Cursor, TaskID: task.ID, Event: event})
		last = event.ID
	}
	if last > log.LastRevision[task.ID] {
		log.LastRevision[task.ID] = last
	}
	return nil
}

func (s *Store) readTaskEventLog() (taskEventLog, error) {
	path := filepath.Join(s.root, "task-events.json")
	data, err := os.ReadFile(path) //#nosec G304 -- path is the fixed task event ledger under the store root
	if os.IsNotExist(err) {
		return taskEventLog{Version: taskEventLogVersion, LastRevision: map[string]uint64{}, Events: []TaskEventRecord{}}, nil
	}
	if err != nil {
		return taskEventLog{}, err
	}
	var log taskEventLog
	if err := json.Unmarshal(data, &log); err != nil {
		return taskEventLog{}, fmt.Errorf("decode task event log: %w", err)
	}
	if log.Version != taskEventLogVersion || log.Events == nil || log.LastRevision == nil {
		return taskEventLog{}, fmt.Errorf("task event log has unsupported or incomplete state")
	}
	for i, event := range log.Events {
		if event.Cursor != uint64(i+1) || event.TaskID == "" {
			return taskEventLog{}, fmt.Errorf("task event log cursor is inconsistent")
		}
	}
	if log.Cursor != uint64(len(log.Events)) {
		return taskEventLog{}, fmt.Errorf("task event log cursor does not match its event count")
	}
	return log, nil
}

func (s *Store) writeTaskEventLog(log taskEventLog) error {
	if log.Events == nil {
		log.Events = []TaskEventRecord{}
	}
	if log.LastRevision == nil {
		log.LastRevision = map[string]uint64{}
	}
	sort.SliceStable(log.Events, func(i, j int) bool { return log.Events[i].Cursor < log.Events[j].Cursor })
	data, err := json.MarshalIndent(log, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(filepath.Join(s.root, "task-events.json"), append(data, '\n'))
}
