package acpbridge

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestCoordinatorNotificationYieldsToForegroundUserTurn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	session := &Session{ctx: ctx}
	reporting := make(chan struct{})
	preempted := make(chan struct{})
	finishReport := make(chan struct{})
	reportAccepted := make(chan bool, 1)
	go func() {
		reportAccepted <- session.TryCoordinatorNotification(ctx, func(reportCtx context.Context) {
			close(reporting)
			<-reportCtx.Done()
			close(preempted)
			select {
			case <-finishReport:
			case <-ctx.Done():
			}
		})
	}()
	select {
	case <-reporting:
	case <-ctx.Done():
		t.Fatal("notification did not take the idle slot")
	}
	if err := session.WithUserTurn(func(string) error {
		t.Fatal("background reporter became authorized as a user")
		return nil
	}); !errors.Is(err, errNoUserTurn) {
		t.Fatalf("notification bound a user turn: %v", err)
	}
	userReady := make(chan error, 1)
	go func() { userReady <- session.beginUserTurn(ctx) }()
	select {
	case <-preempted:
	case <-ctx.Done():
		t.Fatal("user input did not preempt the notification")
	}
	select {
	case <-userReady:
		t.Fatal("the user prompt took the slot while reporting was still active")
	default:
	}
	close(finishReport)
	select {
	case err := <-userReady:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("user did not get the released slot")
	}
	if !<-reportAccepted {
		t.Fatal("report never acquired the original idle slot")
	}
	if err := session.WithUserTurn(func(id string) error {
		if id == "" {
			t.Fatal("active user turn has no host-issued identity")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if session.TryCoordinatorNotification(ctx, func(context.Context) { t.Fatal("report overlapped user turn") }) {
		t.Fatal("user turn held no priority over Coordinator notification")
	}
	session.endUserTurn()
	if err := session.WithUserTurn(func(string) error { return nil }); !errors.Is(err, errNoUserTurn) {
		t.Fatalf("finished user turn still authorizes a handoff: %v", err)
	}
	wokeAfterUserTurn := false
	if !session.TryCoordinatorNotification(ctx, func(reportCtx context.Context) {
		if reportCtx.Err() != nil {
			t.Errorf("retry report context is already canceled: %v", reportCtx.Err())
		}
		wokeAfterUserTurn = true
	}) {
		t.Fatal("pending Coordinator notification did not retry after the user turn")
	}
	if !wokeAfterUserTurn {
		t.Fatal("Coordinator notification did not run after the user turn")
	}
}
