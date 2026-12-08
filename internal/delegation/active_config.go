package delegation

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const activeConfigVersion = 1

type ActiveConfig struct {
	Version     int             `json:"version"`
	Revision    uint64          `json:"revision"`
	Digest      string          `json:"digest"`
	ActivatedAt time.Time       `json:"activated_at"`
	Config      json.RawMessage `json:"config"`
}

// ActivateConfig atomically replaces the active configuration only when its
// canonical JSON changes. Existing task snapshots remain independent.
func (s *Store) ActivateConfig(config []byte) (ActiveConfig, error) {
	if !json.Valid(config) {
		return ActiveConfig{}, fmt.Errorf("active agent configuration must be valid JSON")
	}
	var canonical bytes.Buffer
	if err := json.Compact(&canonical, config); err != nil {
		return ActiveConfig{}, fmt.Errorf("canonicalize active agent configuration: %w", err)
	}
	config = canonical.Bytes()
	digest := sha256.Sum256(config)
	var active ActiveConfig
	err := s.WithLock("active-config", func() error {
		current, err := s.ReadActiveConfig()
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if err == nil && current.Digest == hex.EncodeToString(digest[:]) {
			active = current
			return nil
		}
		revision := uint64(1)
		if err == nil {
			revision = current.Revision + 1
		}
		active = ActiveConfig{Version: activeConfigVersion, Revision: revision, Digest: hex.EncodeToString(digest[:]), ActivatedAt: time.Now().UTC(), Config: append(json.RawMessage(nil), config...)}
		data, err := json.MarshalIndent(active, "", "  ")
		if err != nil {
			return err
		}
		return atomicWrite(filepath.Join(s.root, "active-config.json"), append(data, '\n'))
	})
	return active, err
}

func (s *Store) ReadActiveConfig() (ActiveConfig, error) {
	data, err := os.ReadFile(filepath.Join(s.root, "active-config.json"))
	if err != nil {
		return ActiveConfig{}, err
	}
	var active ActiveConfig
	if err := json.Unmarshal(data, &active); err != nil {
		return ActiveConfig{}, fmt.Errorf("decode active agent configuration: %w", err)
	}
	if active.Version != activeConfigVersion || active.Revision == 0 || !json.Valid(active.Config) {
		return ActiveConfig{}, fmt.Errorf("active agent configuration has unsupported or inconsistent state")
	}
	var canonical bytes.Buffer
	if err := json.Compact(&canonical, active.Config); err != nil {
		return ActiveConfig{}, fmt.Errorf("canonicalize active agent configuration: %w", err)
	}
	digest := sha256.Sum256(canonical.Bytes())
	if active.Digest != hex.EncodeToString(digest[:]) {
		return ActiveConfig{}, fmt.Errorf("active agent configuration digest does not match its content")
	}
	active.Config = append(json.RawMessage(nil), canonical.Bytes()...)
	return active, nil
}
