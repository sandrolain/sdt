package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/sandrolain/sdt/internal/filelock"
)

const agentBindingVersion = 1

var (
	errAgentBindingProvider = errors.New("saved ACP session belongs to a different provider")
	errAgentBindingStale    = errors.New("saved ACP session was replaced by a newer viewer")
)

type agentConversationBinding struct {
	Version          int       `json:"version"`
	LogicalChatID    string    `json:"logical_chat_id"`
	ProviderSession  string    `json:"provider_session_id"`
	ProviderIdentity string    `json:"provider_identity"`
	Generation       uint64    `json:"generation"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

type agentBindingStore struct {
	path     string
	lockPath string
}

func newAgentBindingStore(projectRoot string) *agentBindingStore {
	dir := filepath.Join(projectRoot, ".sdt", "delegation")
	return &agentBindingStore{
		path:     filepath.Join(dir, "main-agent-chat.json"),
		lockPath: filepath.Join(dir, "main-agent-chat.lock"),
	}
}

func agentProviderIdentity(command []string) (string, error) {
	if len(command) == 0 {
		return "", fmt.Errorf("empty agent command")
	}
	data, err := json.Marshal(command)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]), nil
}

// restoreCandidate returns a provider session only when the saved binding belongs to
// this exact resolved argv. An incompatible record remains available for a later
// confirmed fresh session to replace, but its provider handle is never reused.
func (s *agentBindingStore) restoreCandidate(identity string) (agentConversationBinding, bool, error) {
	var binding agentConversationBinding
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return agentConversationBinding{}, false, err
	}
	err := filelock.WithLock(s.lockPath, func() error {
		var err error
		binding, err = s.read()
		return err
	})
	if errors.Is(err, os.ErrNotExist) {
		return agentConversationBinding{}, false, nil
	}
	if err != nil {
		return agentConversationBinding{}, false, err
	}
	if err := binding.validate(); err != nil {
		return agentConversationBinding{}, false, err
	}
	if binding.ProviderIdentity != identity {
		return binding, false, errAgentBindingProvider
	}
	return binding, true, nil
}

// publish replaces only the generation this activation observed. The file lock
// serialises competing viewers; the generation check prevents an older activation
// from overwriting a binding already confirmed by a newer one.
func (s *agentBindingStore) publish(expectedGeneration uint64, sessionID, identity string, now time.Time) (agentConversationBinding, error) {
	var next agentConversationBinding
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return agentConversationBinding{}, err
	}
	err := filelock.WithLock(s.lockPath, func() error {
		current, err := s.read()
		if errors.Is(err, os.ErrNotExist) {
			current = agentConversationBinding{}
		} else if err != nil {
			return err
		} else if err := current.validate(); err != nil {
			return err
		}
		if current.Generation != expectedGeneration {
			return errAgentBindingStale
		}
		if sessionID == "" || identity == "" {
			return fmt.Errorf("incomplete ACP binding")
		}
		createdAt := current.CreatedAt
		if createdAt.IsZero() {
			createdAt = now.UTC()
		}
		next = agentConversationBinding{
			Version: agentBindingVersion, LogicalChatID: "main", ProviderSession: sessionID,
			ProviderIdentity: identity, Generation: current.Generation + 1,
			CreatedAt: createdAt, UpdatedAt: now.UTC(),
		}
		data, err := json.MarshalIndent(next, "", "  ")
		if err != nil {
			return err
		}
		return atomicWriteAgentBinding(s.path, append(data, '\n'))
	})
	return next, err
}

func (s *agentBindingStore) read() (agentConversationBinding, error) {
	data, err := os.ReadFile(s.path) //#nosec G304 -- path is fixed under the project runtime directory
	if err != nil {
		return agentConversationBinding{}, err
	}
	var binding agentConversationBinding
	if err := json.Unmarshal(data, &binding); err != nil {
		return agentConversationBinding{}, fmt.Errorf("read ACP binding: %w", err)
	}
	return binding, nil
}

func (b agentConversationBinding) validate() error {
	if b.Version != agentBindingVersion || b.LogicalChatID != "main" || b.ProviderSession == "" || b.ProviderIdentity == "" || b.Generation == 0 || b.CreatedAt.IsZero() || b.UpdatedAt.IsZero() {
		return fmt.Errorf("invalid saved ACP binding")
	}
	return nil
}

func atomicWriteAgentBinding(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".main-agent-chat-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath) //nolint:errcheck // remove only if rename did not consume it
	if err := tmp.Chmod(0o600); err != nil {
		return errors.Join(err, tmp.Close())
	}
	if _, err := tmp.Write(data); err != nil {
		return errors.Join(err, tmp.Close())
	}
	if err := tmp.Sync(); err != nil {
		return errors.Join(err, tmp.Close())
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	dirHandle, err := os.Open(dir) // #nosec G304 -- dir is the parent of the validated project-local binding path.
	if err != nil {
		return err
	}
	defer dirHandle.Close() //nolint:errcheck // best effort after syncing the directory entry
	return dirHandle.Sync()
}
