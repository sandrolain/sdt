package delegation

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/sandrolain/sdt/internal/agentconfig"
)

const taskSetRecordVersion = 1

type ApprovedTaskSet struct {
	Version      int                 `json:"version"`
	Revision     uint64              `json:"revision"`
	Digest       string              `json:"digest"`
	ConfigDigest string              `json:"config_digest"`
	ApprovedAt   time.Time           `json:"approved_at"`
	TaskSet      agentconfig.TaskSet `json:"task_set"`
}

type ActiveTaskSet struct {
	Version      int       `json:"version"`
	Revision     uint64    `json:"revision"`
	Digest       string    `json:"digest"`
	ConfigDigest string    `json:"config_digest"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// ApproveTaskSet writes an immutable content-addressed revision and then
// atomically moves the active pointer. Reapproving identical content is a no-op.
func (s *Store) ApproveTaskSet(input agentconfig.TaskSet, configDigest string) (ApprovedTaskSet, error) {
	if len(configDigest) != sha256.Size*2 {
		return ApprovedTaskSet{}, fmt.Errorf("active agent configuration digest is invalid")
	}
	if _, err := hex.DecodeString(configDigest); err != nil {
		return ApprovedTaskSet{}, fmt.Errorf("active agent configuration digest is invalid")
	}
	normalized, err := agentconfig.NormalizeTaskSet(input)
	if err != nil {
		return ApprovedTaskSet{}, err
	}
	content, err := json.Marshal(normalized)
	if err != nil {
		return ApprovedTaskSet{}, err
	}
	digestBytes := sha256.Sum256(content)
	digest := hex.EncodeToString(digestBytes[:])
	var approved ApprovedTaskSet
	err = s.WithLock("taskset-active", func() error {
		var active ActiveTaskSet
		_, statErr := os.Stat(s.taskSetActivePath())
		if statErr == nil {
			var readErr error
			active, readErr = s.ReadActiveTaskSet()
			if readErr != nil {
				return readErr
			}
		} else if !os.IsNotExist(statErr) {
			return statErr
		}
		if active.Revision > 0 && active.Digest == digest && active.ConfigDigest == configDigest {
			approved, err = s.ReadTaskSet(active.Revision)
			return err
		}
		revision := uint64(1)
		if active.Revision > 0 {
			revision = active.Revision + 1
		}
		approved = ApprovedTaskSet{Version: taskSetRecordVersion, Revision: revision, Digest: digest, ConfigDigest: configDigest, ApprovedAt: time.Now().UTC(), TaskSet: normalized}
		data, err := json.MarshalIndent(approved, "", "  ")
		if err != nil {
			return err
		}
		if err := atomicWrite(s.taskSetRevisionPath(revision), append(data, '\n')); err != nil {
			return err
		}
		active = ActiveTaskSet{Version: taskSetRecordVersion, Revision: revision, Digest: digest, ConfigDigest: configDigest, UpdatedAt: approved.ApprovedAt}
		data, err = json.MarshalIndent(active, "", "  ")
		if err != nil {
			return err
		}
		return atomicWrite(s.taskSetActivePath(), append(data, '\n'))
	})
	return approved, err
}

func (s *Store) ReadActiveTaskSet() (ActiveTaskSet, error) {
	data, err := os.ReadFile(s.taskSetActivePath())
	if err != nil {
		return ActiveTaskSet{}, err
	}
	var active ActiveTaskSet
	if err := json.Unmarshal(data, &active); err != nil {
		return ActiveTaskSet{}, fmt.Errorf("decode active task set: %w", err)
	}
	if active.Version != taskSetRecordVersion || active.Revision == 0 || len(active.Digest) != sha256.Size*2 || len(active.ConfigDigest) != sha256.Size*2 {
		return ActiveTaskSet{}, fmt.Errorf("active task set has unsupported or inconsistent state")
	}
	revision, err := s.ReadTaskSet(active.Revision)
	if err != nil {
		return ActiveTaskSet{}, err
	}
	if active.Digest != revision.Digest || active.ConfigDigest != revision.ConfigDigest {
		return ActiveTaskSet{}, fmt.Errorf("active task set digest does not match its revision")
	}
	return active, nil
}

func (s *Store) ReadTaskSet(revision uint64) (ApprovedTaskSet, error) {
	if revision == 0 {
		return ApprovedTaskSet{}, fmt.Errorf("task set revision must be positive")
	}
	data, err := os.ReadFile(s.taskSetRevisionPath(revision))
	if err != nil {
		return ApprovedTaskSet{}, err
	}
	var approved ApprovedTaskSet
	if err := json.Unmarshal(data, &approved); err != nil {
		return ApprovedTaskSet{}, fmt.Errorf("decode task set revision %d: %w", revision, err)
	}
	if approved.Version != taskSetRecordVersion || approved.Revision != revision {
		return ApprovedTaskSet{}, fmt.Errorf("task set revision %d has unsupported or inconsistent state", revision)
	}
	if len(approved.ConfigDigest) != sha256.Size*2 {
		return ApprovedTaskSet{}, fmt.Errorf("task set revision %d has an invalid configuration binding", revision)
	}
	if _, err := hex.DecodeString(approved.ConfigDigest); err != nil {
		return ApprovedTaskSet{}, fmt.Errorf("task set revision %d has an invalid configuration binding", revision)
	}
	normalized, err := agentconfig.NormalizeTaskSet(approved.TaskSet)
	if err != nil {
		return ApprovedTaskSet{}, fmt.Errorf("validate task set revision %d: %w", revision, err)
	}
	content, err := json.Marshal(normalized)
	if err != nil {
		return ApprovedTaskSet{}, err
	}
	digest := sha256.Sum256(content)
	if approved.Digest != hex.EncodeToString(digest[:]) {
		return ApprovedTaskSet{}, fmt.Errorf("task set revision %d digest does not match its content", revision)
	}
	return approved, nil
}

func (s *Store) taskSetActivePath() string { return filepath.Join(s.root, "task-set-active.json") }

func (s *Store) taskSetRevisionPath(revision uint64) string {
	return filepath.Join(s.root, "task-sets", fmt.Sprintf("%d.json", revision))
}
