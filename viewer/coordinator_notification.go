package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	gover "github.com/hashicorp/go-version"
	"github.com/sandrolain/sdt/internal/acpbridge"
	"github.com/sandrolain/sdt/internal/agentipc"
	"github.com/sandrolain/sdt/internal/delegation"
)

const (
	coordinatorReportProfile = "copilot-1.0.118-no-tools"
	coordinatorReportModel   = "mai-code-2-flash"
	coordinatorReportTimeout = 35 * time.Second
	coordinatorReportLease   = 45 * time.Second
	coordinatorReportLimit   = 4096
	coordinatorACPTextLimit  = 32 << 10
)

var (
	reportTaskID             = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,80}$`)
	reportVersionLine        = regexp.MustCompile(`(?m)^GitHub Copilot CLI ([0-9]+\.[0-9]+\.[0-9]+)\.?[ \t]*\r?$`)
	reportVersionConstraints = gover.MustConstraints(gover.NewConstraint(">= 1.0.118, < 1.1.0"))
	errReportTool            = errors.New("coordinator reporting does not allow tools")
	errReportReply           = errors.New("restricted reporter did not return a bounded plain-text reply")
	errReportPrompt          = errors.New("restricted ACP prompt failed")
	errReportProcessExit     = errors.New("restricted ACP process did not close cleanly")
)

type coordinatorReporter func(context.Context, string) (answer string, submitted bool, err error)

// watchCoordinatorNotifications is scoped to a reader's connected Agent chat.
// Its reporting model is independent of the model selected in that chat. The
// project service owns task execution independently of this reader. Wake
// receipts and report text survive disconnect and are read by the chat cards.
func (s *server) watchCoordinatorNotifications(ctx context.Context, session *acpbridge.Session) {
	command, ok := s.qualifiedCoordinatorReporter(ctx)
	if !ok {
		return
	}
	owner := "viewer-" + rand.Text()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-session.Context().Done():
			return
		case <-ticker.C:
			if err := s.deliverCoordinatorNotification(ctx, session, command, owner); err != nil && ctx.Err() == nil {
				slog.Warn("sdtviewer: coordinator notification deferred", "err", err)
			}
		}
	}
}

func (s *server) watchBrokerCoordinatorNotifications(ctx context.Context, sessionID string) {
	if !coordinatorReporterDeclared(s.agentCoordinatorNotifications, s.agentCommand) {
		return
	}
	owner := "viewer-" + rand.Text()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.deliverBrokerCoordinatorNotification(ctx, sessionID, owner); err != nil && ctx.Err() == nil {
				slog.Warn("sdtviewer: coordinator notification deferred", "err", err)
			}
		}
	}
}

func coordinatorReporterDeclared(profile string, command []string) bool {
	return profile == coordinatorReportProfile && len(command) == 2 && filepath.Base(command[0]) == "copilot" && command[1] == "--acp"
}

func (s *server) deliverBrokerCoordinatorNotification(ctx context.Context, sessionID, owner string) error {
	chatID := delegation.CoordinatorChatMain
	store := s.coordinatorStoreForRequest()
	state, err := store.ReadCoordinatorState()
	if err != nil {
		return err
	}
	delivery, ok := nextCoordinatorReport(state, chatID, time.Now())
	if !ok {
		return nil
	}
	return submitCoordinatorReport(ctx, store, delivery.ID, sessionID, owner, chatID, func(reportCtx context.Context, fact string) (string, bool, error) {
		var result struct {
			Answer    string `json:"answer"`
			Submitted bool   `json:"submitted"`
			Error     string `json:"error"`
		}
		err := agentipc.PostJSON(reportCtx, s.root, "/v1/agent/report", struct {
			SessionID string `json:"session_id"`
			Fact      string `json:"fact"`
		}{SessionID: sessionID, Fact: fact}, &result)
		if err != nil {
			return "", false, err
		}
		if result.Error != "" {
			return result.Answer, result.Submitted, errors.New(result.Error)
		}
		return result.Answer, result.Submitted, nil
	})
}

func (s *server) qualifiedCoordinatorReporter(context.Context) ([]string, bool) {
	profile := loadViewerConfig(s.root).Agent.CoordinatorNotifications
	command, ok := coordinatorReporterCommand(profile, s.agentCommand, s.self)
	return command, ok
}

func coordinatorReporterVersionSupported(output []byte) bool {
	matches := reportVersionLine.FindSubmatch(output)
	if len(matches) != 2 {
		return false
	}
	version, err := gover.NewSemver(string(matches[1]))
	return err == nil && reportVersionConstraints.Check(version)
}

func coordinatorReporterCommand(profile string, command []string, self string) ([]string, bool) {
	if profile != coordinatorReportProfile || len(command) != 2 || filepath.Base(command[0]) != "copilot" || command[1] != "--acp" {
		return nil, false
	}
	resolved, err := resolveCommand(command, self)
	if err != nil {
		return nil, false
	}
	return append(resolved,
		"--available-tools=sdt-no-tools-probe",
		"--disable-builtin-mcps",
		"--no-custom-instructions",
	), true
}

func (s *server) deliverCoordinatorNotification(ctx context.Context, session *acpbridge.Session, command []string, owner string) error {
	if current, ok := s.commandSession(""); !ok || current != session {
		return nil
	}
	chatID := s.coordinatorChatForSession(session)
	if chatID == "" {
		return nil
	}
	store := s.coordinatorStoreForRequest()
	state, err := store.ReadCoordinatorState()
	if err != nil {
		return err
	}
	delivery, ok := nextCoordinatorReport(state, chatID, time.Now())
	if !ok {
		return nil
	}
	var persistErr error
	session.TryCoordinatorNotification(ctx, func(reportCtx context.Context) {
		if current, ok := s.commandSession(""); !ok || current != session || s.coordinatorChatForSession(session) != chatID {
			return
		}
		persistErr = submitCoordinatorReport(reportCtx, store, delivery.ID, session.ID(), owner, chatID, func(ctx context.Context, fact string) (string, bool, error) {
			return runCoordinatorReporter(ctx, command, fact)
		})
	})
	return persistErr
}

func nextCoordinatorReport(state delegation.CoordinatorState, chatID string, now time.Time) (delegation.CoordinatorDelivery, bool) {
	var next delegation.CoordinatorDelivery
	for id, notification := range state.Notifications {
		if chatID == "" || notification.DestinationChatID != chatID {
			continue
		}
		switch notification.Status {
		case delegation.CoordinatorWakePending, delegation.CoordinatorWakeRetry:
		case delegation.CoordinatorWakeClaimed:
			if now.Before(notification.ClaimExpiresAt) {
				continue
			}
		default:
			continue
		}
		delivery, ok := state.Deliveries[id]
		if ok && delivery.DestinationChatID == chatID &&
			(next.ID == "" || delivery.CreatedAt.Before(next.CreatedAt) || (delivery.CreatedAt.Equal(next.CreatedAt) && id < next.ID)) {
			next = delivery
		}
	}
	return next, next.ID != ""
}

func submitCoordinatorReport(ctx context.Context, store *delegation.Store, deliveryID, sessionID, owner, chatID string, reporter coordinatorReporter) error {
	if ctx.Err() != nil {
		return nil
	}
	// Report scope comes from durable destination and host task identity only.
	// Delivery content and task output can contain instructions and are not sent.
	state, err := store.ReadCoordinatorState()
	if err != nil {
		return err
	}
	delivery, ok := state.Deliveries[deliveryID]
	if !ok || delivery.DestinationChatID != chatID || state.Notifications[deliveryID].DestinationChatID != chatID {
		return nil
	}
	claim, err := store.ClaimCoordinatorNotification(deliveryID, owner, sessionID, time.Now(), coordinatorReportLease)
	if err != nil {
		// Another reader may have claimed this delivery or its expired claim was
		// marked uncertain. Reconcile from the durable state on the next tick.
		return nil
	}
	fact, ok := coordinatorReportFact(delivery, state.Events)
	status, message := delegation.CoordinatorWakeUnsupported, "no significant host-authored fact is available"
	var report []string
	if ok {
		text, submitted, err := reporter(ctx, fact)
		switch {
		case err == nil:
			status, message = delegation.CoordinatorWakeSent, ""
			report = []string{text}
		case submitted:
			status, message = delegation.CoordinatorWakeUncertain, coordinatorReportFailure(err)
		default:
			status, message = delegation.CoordinatorWakeRetry, "the restricted reporting turn could not start"
		}
	}
	return store.SetCoordinatorNotificationOutcome(deliveryID, owner, claim.Generation, status, message, time.Now(), report...)
}

func coordinatorReportFailure(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "the submitted reporting turn was interrupted by a user turn or disconnection"
	case errors.Is(err, context.DeadlineExceeded):
		return "the submitted reporting turn exceeded its deadline"
	case errors.Is(err, errReportTool):
		return "the restricted ACP reporter attempted to use a tool"
	case errors.Is(err, errReportReply):
		return "the restricted ACP reporter returned no bounded plain-text reply"
	case errors.Is(err, errReportPrompt):
		return "the provider refused or failed the restricted ACP prompt"
	case errors.Is(err, errReportProcessExit):
		return "the restricted ACP process did not close cleanly"
	default:
		return "the restricted reporting turn was submitted without a usable reply"
	}
}

func coordinatorReportFact(delivery delegation.CoordinatorDelivery, events []delegation.CoordinatorEvent) (string, bool) {
	if delivery.Kind == coordinatorApprovalKind && delivery.ResolvedAt.IsZero() {
		return "A Coordinator card is waiting for the user's decision.", true
	}
	if delivery.Kind != "report" {
		return "", false
	}
	for _, event := range events {
		if event.ID != delivery.EventID {
			continue
		}
		if event.Origin == delegation.CoordinatorHandoffOrigin {
			return "The Coordinator did not start a recent delegation and posted an update in this chat.", true
		}
		if event.Kind != delegation.CoordinatorEventTaskTransition || !reportTaskID.MatchString(event.WorkID) {
			return "", false
		}
		var transition struct {
			Event  string `json:"event"`
			Status string `json:"status"`
		}
		if json.Unmarshal(event.Payload, &transition) != nil {
			return "", false
		}
		return coordinatorTaskReportFact(event.WorkID, delegation.ClassifyCoordinatorOutcome(transition.Event, transition.Status))
	}
	return "", false
}

func coordinatorTaskReportFact(taskID string, outcome delegation.CoordinatorOutcome) (string, bool) {
	var status string
	switch outcome {
	case delegation.CoordinatorOutcomeReady:
		status = "has a result ready for review"
	case delegation.CoordinatorOutcomeCompleted:
		status = "has completed"
	case delegation.CoordinatorOutcomeFailed:
		status = "reported a failure"
	case delegation.CoordinatorOutcomeIntervention:
		status = "needs your attention"
	case delegation.CoordinatorOutcomeCancelled:
		status = "was cancelled"
	default:
		return "", false
	}
	return fmt.Sprintf("Coordinator task %q %s.", taskID, status), true
}

// runCoordinatorReporter starts a fresh, restricted ACP process. It never uses
// or reopens the provider session that owns the user's interactive transcript.
// Any prompt submission that does not yield a report is conservatively uncertain.
func runCoordinatorReporter(ctx context.Context, command []string, fact string) (answer string, submitted bool, runErr error) {
	reportCtx, cancel := context.WithTimeout(ctx, coordinatorReportTimeout)
	defer cancel()
	root, err := os.MkdirTemp("", "sdt-coordinator-report-")
	if err != nil {
		return "", false, err
	}
	defer func() {
		if err := os.RemoveAll(root); err != nil {
			slog.Debug("sdtviewer: could not remove temporary Coordinator reporting workspace")
		}
	}()
	bridge := acpbridge.New(acpbridge.Options{
		Root: root, Version: version, Models: []string{coordinatorReportModel},
		PermissionHandler: func(context.Context, acpbridge.Permission) (string, error) { return "", errReportTool },
		FileAuthorizer:    func(context.Context, string, string, string) error { return errReportTool },
	})
	defer func() {
		if err := bridge.Close(); err != nil {
			runErr = errors.Join(runErr, errReportProcessExit, err)
		}
	}()
	if _, err := bridge.Start(reportCtx, command, root); err != nil {
		return "", false, err
	}
	session, err := bridge.CurrentSession(reportCtx)
	if err != nil {
		return "", false, err
	}
	if currentCoordinatorReportModel(session) != coordinatorReportModel {
		return "", false, errors.New("the qualified Coordinator report model was not selected")
	}
	if err := reportCtx.Err(); err != nil {
		return "", false, err
	}
	before := len(session.State().Snapshot().Messages)
	receipt := rand.Text()
	begin, end := coordinatorReportDelimiters(receipt)
	prompt := fmt.Sprintf("Write one short plain-text notification for the user based solely on the verified Coordinator status below. Preserve the task identifier if present. Do not invent details or take any action. End your response with the following three-line frame, with the markers copied exactly and no Markdown:\n%s\n{\"notification\":\"Your notification text\"}\n%s\n\nVerified Coordinator status: %s", begin, end, fact)
	if err := session.Prompt(reportCtx, prompt); err != nil {
		return "", true, errors.Join(errReportPrompt, err)
	}
	messages := session.State().Snapshot().Messages
	if before > len(messages) {
		return "", true, errors.New("the reporting transcript changed during an active turn")
	}
	answer, err = coordinatorReporterText(messages[before:], receipt)
	return answer, true, err
}

func currentCoordinatorReportModel(session *acpbridge.Session) string {
	for _, raw := range session.State().Snapshot().Config {
		var option struct {
			Category     string `json:"category"`
			ID           string `json:"id"`
			CurrentValue string `json:"currentValue"`
		}
		if json.Unmarshal(raw, &option) == nil && (option.Category == "model" || option.ID == "model") {
			return option.CurrentValue
		}
	}
	return ""
}

func coordinatorReportDelimiters(receipt string) (string, string) {
	return "[BEGIN_SDT_NOTIFICATION_" + receipt + "]", "[END_SDT_NOTIFICATION_" + receipt + "]"
}

func coordinatorReporterText(messages []acpbridge.Message, receipt string) (string, error) {
	var text strings.Builder
	for _, message := range messages {
		if message.Role != acpbridge.RoleAssistant {
			continue
		}
		if text.Len() > 0 && text.Len() < coordinatorACPTextLimit {
			// ACP chunks within one message retain their exact boundaries; a new
			// message starts a new line even if Copilot omitted the line break.
			text.WriteByte('\n')
		}
		for _, part := range message.Parts {
			if part.ToolCall != nil || part.Permission != nil || part.Elicitation != nil {
				return "", errReportTool
			}
			if part.Kind == acpbridge.PartText {
				if len(part.Text) > coordinatorACPTextLimit-text.Len() {
					return "", errReportReply
				}
				text.WriteString(part.Text)
			}
		}
	}
	return decodeCoordinatorReport(text.String(), receipt)
}

func decodeCoordinatorReport(raw, receipt string) (string, error) {
	begin, end := coordinatorReportDelimiters(receipt)
	raw = strings.TrimSpace(raw)
	if !utf8.ValidString(raw) || !strings.HasSuffix(raw, "\n"+end) {
		return "", errReportReply
	}
	jsonTail := strings.TrimSuffix(raw, "\n"+end)
	lastBegin := strings.LastIndex(jsonTail, begin+"\n")
	if lastBegin < 0 || (lastBegin > 0 && jsonTail[lastBegin-1] != '\n') {
		return "", errReportReply
	}
	var result struct {
		Notification string `json:"notification"`
	}
	decoder := json.NewDecoder(strings.NewReader(jsonTail[lastBegin+len(begin)+1:]))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil {
		return "", errReportReply
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return "", errReportReply
	}
	reply := result.Notification
	if len(reply) > coordinatorReportLimit || !utf8.ValidString(reply) || strings.ContainsFunc(reply, func(r rune) bool {
		return unicode.IsControl(r) && r != '\r' && r != '\n' && r != '\t'
	}) {
		return "", errReportReply
	}
	if collapsed := strings.Join(strings.Fields(reply), " "); collapsed != "" {
		return collapsed, nil
	}
	return "", errReportReply
}
