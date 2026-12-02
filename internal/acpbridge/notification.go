package acpbridge

import (
	"context"
	"crypto/rand"
	"errors"
)

var errNoUserTurn = errors.New("the ACP session has no active user turn")

type coordinatorTurn struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func (s *Session) beginUserTurn(ctx context.Context) error {
	s.turnsMu.Lock()
	if s.running {
		s.turnsMu.Unlock()
		return ErrTurnRunning
	}
	// Reserve the slot for the user before releasing the mutex. A waiting
	// notification cannot take the slot between cancellation and prompt start.
	s.running = true
	notification := s.coordinatorNotification
	s.turnsMu.Unlock()
	if notification != nil {
		notification.cancel()
		select {
		case <-notification.done:
		case <-ctx.Done():
			s.endUserTurn()
			return ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		s.endUserTurn()
		return err
	}
	s.turnsMu.Lock()
	s.userTurnID = rand.Text()
	s.turnsMu.Unlock()
	return nil
}

func (s *Session) endUserTurn() {
	s.turnsMu.Lock()
	s.userTurnID = ""
	s.running = false
	s.turnsMu.Unlock()
}

// WithUserTurn binds a host-side action to the currently active user prompt.
// The action completes before that prompt can release or replace its identity.
func (s *Session) WithUserTurn(action func(string) error) error {
	s.turnsMu.Lock()
	defer s.turnsMu.Unlock()
	if s.userTurnID == "" || s.Context().Err() != nil {
		return errNoUserTurn
	}
	return action(s.userTurnID)
}

// TryCoordinatorNotification gives a background reporter an idle slot without
// adding any content to the foreground ACP session. The caller must stop its
// separate reporting process on cancellation. A user prompt preempts the
// notification and retains the slot while waiting for that process to exit.
func (s *Session) TryCoordinatorNotification(ctx context.Context, report func(context.Context)) bool {
	s.turnsMu.Lock()
	if s.running || s.coordinatorNotification != nil || ctx.Err() != nil || s.Context().Err() != nil {
		s.turnsMu.Unlock()
		return false
	}
	reportCtx, cancel := context.WithCancel(ctx)
	turn := &coordinatorTurn{cancel: cancel, done: make(chan struct{})}
	s.coordinatorNotification = turn
	s.turnsMu.Unlock()
	stop := context.AfterFunc(s.Context(), cancel)
	defer func() {
		stop()
		cancel()
		s.turnsMu.Lock()
		s.coordinatorNotification = nil
		close(turn.done)
		s.turnsMu.Unlock()
	}()
	report(reportCtx)
	return true
}
