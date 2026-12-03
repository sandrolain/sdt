package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAgentBindingMissingCompatibleAndIncompatibleProviders(t *testing.T) {
	store := newAgentBindingStore(t.TempDir())
	if _, ok, err := store.restoreCandidate("provider-a"); err != nil || ok {
		t.Fatalf("missing binding = compatible %t, %v", ok, err)
	}
	created := time.Date(2026, 12, 2, 20, 0, 0, 0, time.UTC)
	binding, err := store.publish(0, "session-a", "provider-a", created)
	if err != nil {
		t.Fatalf("publish initial binding: %v", err)
	}
	if binding.LogicalChatID != "main" || binding.Generation != 1 || !binding.CreatedAt.Equal(created) {
		t.Fatalf("initial binding = %+v", binding)
	}
	loaded, ok, err := store.restoreCandidate("provider-a")
	if err != nil || !ok || loaded.ProviderSession != "session-a" {
		t.Fatalf("compatible binding = %+v, %t, %v", loaded, ok, err)
	}
	if _, ok, err := store.restoreCandidate("provider-b"); ok || !errors.Is(err, errAgentBindingProvider) {
		t.Fatalf("incompatible provider = compatible %t, %v", ok, err)
	}
	info, err := os.Stat(store.path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("binding permissions = %v, %v", info, err)
	}
}

func TestAgentBindingRejectsStaleWriterAndAtomicallyPublishesReplacement(t *testing.T) {
	store := newAgentBindingStore(t.TempDir())
	firstAt := time.Date(2026, 12, 2, 20, 0, 0, 0, time.UTC)
	first, err := store.publish(0, "session-a", "provider-a", firstAt)
	if err != nil {
		t.Fatal(err)
	}
	secondAt := firstAt.Add(time.Minute)
	second, err := store.publish(first.Generation, "session-b", "provider-b", secondAt)
	if err != nil {
		t.Fatalf("publish replacement: %v", err)
	}
	if second.Generation != 2 || second.ProviderSession != "session-b" || !second.CreatedAt.Equal(firstAt) || !second.UpdatedAt.Equal(secondAt) {
		t.Fatalf("replacement binding = %+v", second)
	}
	if _, err := store.publish(first.Generation, "stale-session", "provider-a", secondAt.Add(time.Minute)); !errors.Is(err, errAgentBindingStale) {
		t.Fatalf("stale writer error = %v", err)
	}
	loaded, ok, err := store.restoreCandidate("provider-b")
	if err != nil || !ok || loaded.ProviderSession != "session-b" || loaded.Generation != 2 {
		t.Fatalf("read after atomic replace = %+v, %t, %v", loaded, ok, err)
	}
	if _, err := os.Stat(filepath.Dir(store.path)); err != nil {
		t.Fatalf("binding directory missing: %v", err)
	}
}

func TestAgentProviderIdentityHashesResolvedArgv(t *testing.T) {
	one, err := agentProviderIdentity([]string{"/usr/bin/copilot", "--acp"})
	if err != nil {
		t.Fatal(err)
	}
	two, err := agentProviderIdentity([]string{"/usr/bin/copilot", "--acp"})
	if err != nil || one != two {
		t.Fatalf("same argv identity = %q, %q, %v", one, two, err)
	}
	other, err := agentProviderIdentity([]string{"/usr/bin/copilot", "--other"})
	if err != nil || one == other {
		t.Fatalf("different argv identity = %q, %q, %v", one, other, err)
	}
}
