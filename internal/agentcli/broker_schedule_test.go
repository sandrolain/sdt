//go:build unix

package agentcli

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sandrolain/sdt/internal/delegation"
)

func brokerSchedule(id string) coordinatorSchedule {
	return coordinatorSchedule{ID: id, Plan: "context/plan/p.md", Phase: "Phase 1", WorkID: "c1", Role: "reviewer", DueAt: "2030-01-01T00:00:00Z"}
}

func TestBrokerScheduleValidation(t *testing.T) {
	valid := brokerSchedule("nightly")
	valid.Every = "1h"
	valid.Expires = "2030-01-02T00:00:00Z"
	due, every, expires, err := validateCoordinatorSchedule(valid)
	if err != nil {
		t.Fatalf("valid schedule rejected: %v", err)
	}
	if due != time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC) || every != time.Hour || expires != time.Date(2030, 1, 2, 0, 0, 0, 0, time.UTC) {
		t.Fatalf("normalized schedule = %v %v %v", due, every, expires)
	}
	dotted := brokerSchedule("dotted")
	dotted.Plan = "./context/plan/p.md"
	if _, _, _, err := validateCoordinatorSchedule(dotted); err != nil {
		t.Fatalf("cleaned relative plan rejected: %v", err)
	}

	cases := map[string]func(*coordinatorSchedule){
		"empty id":          func(s *coordinatorSchedule) { s.ID = "" },
		"unsafe id":         func(s *coordinatorSchedule) { s.ID = "bad id!" },
		"blank plan":        func(s *coordinatorSchedule) { s.Plan = " " },
		"blank phase":       func(s *coordinatorSchedule) { s.Phase = "" },
		"blank work id":     func(s *coordinatorSchedule) { s.WorkID = "" },
		"unknown role":      func(s *coordinatorSchedule) { s.Role = "wizard" },
		"absolute plan":     func(s *coordinatorSchedule) { s.Plan = "/etc/p.md" },
		"dot plan":          func(s *coordinatorSchedule) { s.Plan = "." },
		"parent plan":       func(s *coordinatorSchedule) { s.Plan = ".." },
		"escaping plan":     func(s *coordinatorSchedule) { s.Plan = "../outside.md" },
		"non-rfc3339 due":   func(s *coordinatorSchedule) { s.DueAt = "tomorrow" },
		"non-positive step": func(s *coordinatorSchedule) { s.Every = "0s" },
		"bad step":          func(s *coordinatorSchedule) { s.Every = "soon" },
		"bad expiry":        func(s *coordinatorSchedule) { s.Expires = "later" },
		"expiry before due": func(s *coordinatorSchedule) { s.Expires = "2029-12-31T00:00:00Z" },
	}
	for name, mutate := range cases {
		schedule := brokerSchedule("case")
		mutate(&schedule)
		if _, _, _, err := validateCoordinatorSchedule(schedule); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
}

func TestBrokerScheduleOccurrenceCursorArithmetic(t *testing.T) {
	due := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	step := time.Hour
	cases := []struct {
		name    string
		now     time.Time
		every   time.Duration
		expires time.Time
		cursor  time.Time
		latest  time.Time
		skipped uint64
		due     bool
	}{
		{name: "one-shot before due", now: due.Add(-time.Minute), due: false},
		{name: "one-shot first run", now: due.Add(time.Minute), latest: due, due: true},
		{name: "one-shot already run", now: due.Add(time.Minute), cursor: due, due: false},
		{name: "recurring before due", now: due.Add(-time.Minute), every: step, due: false},
		{name: "recurring first run skips earlier steps", now: due.Add(2*step + step/2), every: step, latest: due.Add(2 * step), skipped: 2, due: true},
		{name: "recurring cursor at latest", now: due.Add(2*step + step/2), every: step, cursor: due.Add(2 * step), due: false},
		{name: "recurring cursor before due", now: due.Add(2 * step), every: step, cursor: due.Add(-step), latest: due.Add(2 * step), skipped: 2, due: true},
		{name: "recurring cursor inside series", now: due.Add(3*step + step/2), every: step, cursor: due.Add(step), latest: due.Add(3 * step), skipped: 1, due: true},
		{name: "recurring expired", now: due.Add(3*step + step/2), every: step, expires: due.Add(step), due: false},
		{name: "one-shot expired", now: due.Add(time.Hour), expires: due.Add(time.Minute), due: false},
	}
	for _, tc := range cases {
		latest, skipped, isDue, err := coordinatorScheduleOccurrence(tc.now, due, tc.every, tc.expires, tc.cursor)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if isDue != tc.due {
			t.Fatalf("%s: due=%v want %v", tc.name, isDue, tc.due)
		}
		if tc.due && (!latest.Equal(tc.latest) || skipped != tc.skipped) {
			t.Fatalf("%s: latest=%v skipped=%d; want %v %d", tc.name, latest, skipped, tc.latest, tc.skipped)
		}
	}
	if _, err := coordinatorDurationCount(-1); err == nil {
		t.Fatal("negative occurrence count accepted")
	}
}

func TestBrokerScheduleEventMatchingRejectsDrift(t *testing.T) {
	schedule := brokerSchedule("nightly")
	schedule.Every = "1h"
	due := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	now := due.Add(90 * time.Minute)
	payload := func(mutate map[string]string) json.RawMessage {
		fields := map[string]string{"schedule_id": "nightly", "plan": "context/plan/p.md", "phase": "Phase 1", "work_id": "c1", "role": "reviewer"}
		for k, v := range mutate {
			fields[k] = v
		}
		data, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	match := delegation.CoordinatorEvent{ScheduleID: "nightly", OccurrenceAt: due.Add(time.Hour), Payload: payload(nil)}
	if !coordinatorScheduleMatchesEvent(schedule, match, now) {
		t.Fatal("matching recurring event rejected")
	}
	cases := map[string]delegation.CoordinatorEvent{
		"other schedule":   {ScheduleID: "other", OccurrenceAt: due.Add(time.Hour), Payload: payload(nil)},
		"before due":       {ScheduleID: "nightly", OccurrenceAt: due.Add(-time.Hour), Payload: payload(nil)},
		"in the future":    {ScheduleID: "nightly", OccurrenceAt: now.Add(time.Hour), Payload: payload(nil)},
		"off the grid":     {ScheduleID: "nightly", OccurrenceAt: due.Add(90 * time.Minute), Payload: payload(nil)},
		"broken payload":   {ScheduleID: "nightly", OccurrenceAt: due.Add(time.Hour), Payload: json.RawMessage(`{`)},
		"payload work id":  {ScheduleID: "nightly", OccurrenceAt: due.Add(time.Hour), Payload: payload(map[string]string{"work_id": "c9"})},
		"payload plan":     {ScheduleID: "nightly", OccurrenceAt: due.Add(time.Hour), Payload: payload(map[string]string{"plan": "context/plan/other.md"})},
		"payload schedule": {ScheduleID: "nightly", OccurrenceAt: due.Add(time.Hour), Payload: payload(map[string]string{"schedule_id": "other"})},
		"payload phase":    {ScheduleID: "nightly", OccurrenceAt: due.Add(time.Hour), Payload: payload(map[string]string{"phase": "Phase 2"})},
		"payload role":     {ScheduleID: "nightly", OccurrenceAt: due.Add(time.Hour), Payload: payload(map[string]string{"role": "backend"})},
	}
	for name, event := range cases {
		if coordinatorScheduleMatchesEvent(schedule, event, now) {
			t.Fatalf("%s accepted", name)
		}
	}

	oneShot := brokerSchedule("once")
	oneShotEvent := delegation.CoordinatorEvent{ScheduleID: "once", OccurrenceAt: due, Payload: payload(map[string]string{"schedule_id": "once"})}
	if !coordinatorScheduleMatchesEvent(oneShot, oneShotEvent, now) {
		t.Fatal("matching one-shot event rejected")
	}
	oneShotEvent.OccurrenceAt = due.Add(time.Second)
	if coordinatorScheduleMatchesEvent(oneShot, oneShotEvent, now) {
		t.Fatal("one-shot event at a different instant accepted")
	}
	expired := schedule
	expired.Expires = due.Add(time.Hour).Format(time.RFC3339)
	if coordinatorScheduleMatchesEvent(expired, match, now) {
		t.Fatal("event after expiry accepted")
	}
}

func TestBrokerActiveScheduleAndIdentifiers(t *testing.T) {
	schedules := []coordinatorSchedule{brokerSchedule("a"), brokerSchedule("a"), brokerSchedule("b")}
	if _, ok := activeCoordinatorSchedule(schedules, "a"); ok {
		t.Fatal("duplicate schedule treated as active")
	}
	if _, ok := activeCoordinatorSchedule(schedules, ""); ok {
		t.Fatal("empty schedule ID treated as active")
	}
	if match, ok := activeCoordinatorSchedule(schedules, "b"); !ok || match.ID != "b" {
		t.Fatalf("unique schedule = %+v, %v", match, ok)
	}
	due := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	if coordinatorScheduleEventID("a", due) == coordinatorScheduleEventID("b", due) {
		t.Fatal("distinct schedules share an event ID")
	}
	if coordinatorScheduleEventID("a", due) != coordinatorScheduleEventID("a", due.In(time.FixedZone("x", 3600))) {
		t.Fatal("event ID depends on the zone of the occurrence")
	}
	if coordinatorTransitionID("t1", 1) == coordinatorTransitionID("t1", 2) || !strings.HasPrefix(coordinatorTransitionID("t1", 1), "task") {
		t.Fatal("transition IDs are not distinct task-scoped keys")
	}
	if !sameCoordinatorWorkItemSnapshot(delegation.CoordinatorWorkItem{ID: "c1", Brief: "b", Plan: "p", Phase: "f", Roles: []string{"r"}},
		delegation.CoordinatorWorkItem{ID: "c1", Brief: "b", Plan: "p", Phase: "f", Roles: []string{"r"}}) {
		t.Fatal("identical work items differ")
	}
	if sameCoordinatorWorkItemSnapshot(delegation.CoordinatorWorkItem{ID: "c1", Brief: "b"}, delegation.CoordinatorWorkItem{ID: "c1", Brief: "c"}) {
		t.Fatal("changed brief compared equal")
	}
}

func TestBrokerEnqueueDueSchedulesIsIdempotentAndRejectsDuplicates(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeBrokerProject(t, env, "")
	store := delegation.NewOrchestrationStore(root)
	if err := store.SetCoordinatorConversation(delegation.CoordinatorConversation{ID: "projectbot"}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2030, 1, 2, 0, 0, 0, 0, time.UTC)
	dup := brokerSchedule("dup")
	if err := enqueueDueCoordinatorSchedules(now, []coordinatorSchedule{dup, dup}, store); err == nil || !strings.Contains(err.Error(), "more than once") {
		t.Fatalf("duplicate schedules = %v", err)
	}
	if events, err := store.CoordinatorEvents(); err != nil || len(events) != 0 {
		t.Fatalf("duplicate schedule enqueued events: %+v, %v", events, err)
	}

	invalid := brokerSchedule("broken")
	invalid.Plan = "../escape.md"
	good := brokerSchedule("nightly")
	good.Every = "1h"
	if err := enqueueDueCoordinatorSchedules(now, []coordinatorSchedule{invalid, good}, store); err == nil || !strings.Contains(err.Error(), "project-relative") {
		t.Fatalf("invalid schedule error = %v", err)
	}
	events, err := store.CoordinatorEvents()
	if err != nil || len(events) != 1 || events[0].ScheduleID != "nightly" || events[0].SkippedCount != 24 {
		t.Fatalf("valid schedule events = %+v, %v", events, err)
	}
	if err := enqueueDueCoordinatorSchedules(now, []coordinatorSchedule{good}, store); err != nil {
		t.Fatal(err)
	}
	events, err = store.CoordinatorEvents()
	if err != nil || len(events) != 1 {
		t.Fatalf("repeat enqueue changed events: %+v, %v", events, err)
	}
	if err := enqueueDueCoordinatorSchedules(now.Add(time.Hour), []coordinatorSchedule{good}, store); err != nil {
		t.Fatal(err)
	}
	events, err = store.CoordinatorEvents()
	if err != nil || len(events) != 2 {
		t.Fatalf("next occurrence not enqueued: %+v, %v", events, err)
	}
}
