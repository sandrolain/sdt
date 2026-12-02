package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"github.com/sandrolain/sdt/internal/delegation"
)

func (s *server) processCoordinatorInbox(ctx context.Context, owner string) error {
	store := s.coordinatorStoreForRequest()
	if _, err := ensureCoordinatorConversation(store); err != nil {
		return err
	}
	if err := s.enqueueTaskTransitions(store); err != nil {
		return err
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		return err
	}
	now := time.Now()
	var pending []delegation.CoordinatorEvent
	for _, event := range state.Events {
		if event.Status == delegation.CoordinatorEventPending ||
			(event.Status == delegation.CoordinatorEventClaimed && !now.Before(event.ClaimExpiresAt)) {
			pending = append(pending, event)
		}
	}
	sort.Slice(pending, func(i, j int) bool { return pending[i].CreatedAt.Before(pending[j].CreatedAt) })
	for _, event := range pending {
		if err := s.processCoordinatorEventAs(ctx, store, event.ID, owner); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			slog.Warn("sdtviewer: coordinator event deferred", "event_id", event.ID, "err", err)
		}
	}
	return nil
}

func (s *server) enqueueTaskTransitions(store *delegation.Store) error {
	tasks, err := delegation.NewStore(s.root).List()
	if err != nil {
		return err
	}
	state, err := store.ReadCoordinatorState()
	if err != nil {
		return err
	}
	lastSeen := make(map[string]uint64)
	destinationByTask := make(map[string]string)
	for _, event := range state.Events {
		if event.Kind == delegation.CoordinatorEventTaskTransition && event.WorkID != "" && event.Revision > lastSeen[event.WorkID] {
			lastSeen[event.WorkID] = event.Revision
		}
	}
	for _, action := range state.Actions {
		if action.DestinationChatID != "" {
			destinationByTask[action.TaskID] = action.DestinationChatID
		}
	}
	conversation, err := ensureCoordinatorConversation(store)
	if err != nil {
		return err
	}
	for _, task := range tasks {
		if len(task.Events) == 0 {
			continue
		}
		startAt := 0
		if lastSeen[task.ID] == 0 {
			// On first observation, surface current state once; later scans replay every
			// state event after the durable revision cursor.
			startAt = len(task.Events) - 1
		}
		for _, taskEvent := range task.Events[startAt:] {
			if taskEvent.ID <= lastSeen[task.ID] {
				continue
			}
			payload := map[string]string{"event": taskEvent.Type, "summary": taskEvent.Summary}
			if taskEvent.ID == task.Revision {
				payload["status"] = string(task.Status)
			}
			encoded, err := json.Marshal(payload)
			if err != nil {
				return err
			}
			if err := store.EnqueueCoordinatorEvent(delegation.CoordinatorEvent{
				ID: coordinatorTaskEventID(task.ID, taskEvent.ID), Kind: delegation.CoordinatorEventTaskTransition,
				ConversationID: conversation.ID, DestinationChatID: destinationByTask[task.ID], WorkID: task.ID, Revision: taskEvent.ID, Payload: encoded,
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func coordinatorTaskEventID(taskID string, eventID uint64) string {
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d", taskID, eventID)))
	return "task" + hex.EncodeToString(digest[:16])
}
