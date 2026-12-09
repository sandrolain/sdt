//go:build unix

package agentcli

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	gover "github.com/hashicorp/go-version"
	"github.com/sandrolain/sdt/internal/acpbridge"
)

const (
	coordinatorReportProfile = "copilot-1.0.118-no-tools"
	coordinatorReportModel   = "mai-code-2-flash"
	coordinatorReportLimit   = 4096
	coordinatorACPTextLimit  = 32 << 10
)

var (
	coordinatorReportVersionLine        = regexp.MustCompile(`(?m)^GitHub Copilot CLI ([0-9]+\.[0-9]+\.[0-9]+)\.?[ \t]*\r?$`)
	coordinatorReportVersionConstraints = gover.MustConstraints(gover.NewConstraint(">= 1.0.118, < 1.1.0"))
	errCoordinatorReportTool            = errors.New("coordinator reporting does not allow tools")
	errCoordinatorReportReply           = errors.New("restricted reporter did not return a bounded plain-text reply")
	errCoordinatorReportPrompt          = errors.New("restricted ACP prompt failed")
	errCoordinatorReportProcessExit     = errors.New("restricted ACP process did not close cleanly")
)

type coordinatorReportResult struct {
	Answer    string `json:"answer,omitempty"`
	Submitted bool   `json:"submitted"`
	Error     string `json:"error,omitempty"`
}

func (runtime *agentRuntime) report(ctx context.Context, sessionID, fact string) coordinatorReportResult {
	if strings.TrimSpace(fact) == "" || len(fact) > coordinatorACPTextLimit {
		return coordinatorReportResult{Error: "verified coordinator fact is invalid"}
	}
	if err := runtime.loadConfig(); err != nil {
		return coordinatorReportResult{Error: err.Error()}
	}
	runtime.mu.Lock()
	bridge, profile, command := runtime.bridge, runtime.reportProfile, append([]string(nil), runtime.argv...)
	runtime.mu.Unlock()
	if bridge == nil || !bridge.Activated() {
		return coordinatorReportResult{Error: acpbridge.ErrNotActivated.Error()}
	}
	session, err := bridge.CurrentSession(ctx)
	if err != nil || (sessionID != "" && session.ID() != sessionID) {
		return coordinatorReportResult{Error: "the active coordinator chat changed"}
	}
	if profile != coordinatorReportProfile || len(command) != 2 || filepath.Base(command[0]) != "copilot" || command[1] != "--acp" {
		return coordinatorReportResult{Error: "the project has no qualified restricted Coordinator reporter"}
	}
	var result coordinatorReportResult
	started := session.TryCoordinatorNotification(ctx, func(reportCtx context.Context) {
		answer, submitted, reportErr := runCoordinatorReporter(reportCtx, runtime.root, command, fact)
		result = coordinatorReportResult{Answer: answer, Submitted: submitted}
		if reportErr != nil {
			result.Error = reportErr.Error()
		}
	})
	if !started {
		return coordinatorReportResult{Error: "the active agent session is busy"}
	}
	return result
}

func runCoordinatorReporter(ctx context.Context, projectRoot string, command []string, fact string) (answer string, submitted bool, runErr error) {
	reportCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	workspaceParent := filepath.Join(projectRoot, ".sdt", "tmp")
	if err := os.MkdirAll(workspaceParent, 0o700); err != nil {
		return "", false, fmt.Errorf("could not prepare the restricted reporting workspace: %w", err)
	}
	root, err := os.MkdirTemp(workspaceParent, "coordinator-report-")
	if err != nil {
		return "", false, err
	}
	defer func() {
		if err := os.RemoveAll(root); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("remove restricted reporting workspace: %w", err))
		}
	}()
	if err := verifyCoordinatorReporterVersion(reportCtx, command[0]); err != nil {
		return "", false, err
	}
	command = append(append([]string(nil), command...), "--available-tools=sdt-no-tools-probe", "--disable-builtin-mcps", "--no-custom-instructions")
	bridge := acpbridge.New(acpbridge.Options{
		Root: root, Version: "dev", Models: []string{coordinatorReportModel},
		PermissionHandler: func(context.Context, acpbridge.Permission) (string, error) { return "", errCoordinatorReportTool },
		FileAuthorizer:    func(context.Context, string, string, string) error { return errCoordinatorReportTool },
	})
	defer func() {
		if err := bridge.Close(); err != nil {
			runErr = errors.Join(runErr, errCoordinatorReportProcessExit, err)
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
		return "", true, errors.Join(errCoordinatorReportPrompt, err)
	}
	messages := session.State().Snapshot().Messages
	if before > len(messages) {
		return "", true, errors.New("the reporting transcript changed during an active turn")
	}
	answer, err = coordinatorReporterText(messages[before:], receipt)
	return answer, true, err
}

func verifyCoordinatorReporterVersion(ctx context.Context, executable string) error {
	checkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	check := exec.CommandContext(checkCtx, executable, "--version") // #nosec G204 -- Executable is resolved from the project-declared ACP command.
	check.WaitDelay = time.Second
	output, err := check.Output()
	if err != nil {
		return err
	}
	matches := coordinatorReportVersionLine.FindSubmatch(output)
	if len(matches) != 2 {
		return errors.New("the configured Coordinator reporter version is unsupported")
	}
	version, err := gover.NewSemver(string(matches[1]))
	if err != nil || !coordinatorReportVersionConstraints.Check(version) {
		return errors.New("the configured Coordinator reporter version is unsupported")
	}
	return nil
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
			text.WriteByte('\n')
		}
		for _, part := range message.Parts {
			if part.ToolCall != nil || part.Permission != nil || part.Elicitation != nil {
				return "", errCoordinatorReportTool
			}
			if part.Kind == acpbridge.PartText {
				if len(part.Text) > coordinatorACPTextLimit-text.Len() {
					return "", errCoordinatorReportReply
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
		return "", errCoordinatorReportReply
	}
	jsonTail := strings.TrimSuffix(raw, "\n"+end)
	lastBegin := strings.LastIndex(jsonTail, begin+"\n")
	if lastBegin < 0 || (lastBegin > 0 && jsonTail[lastBegin-1] != '\n') {
		return "", errCoordinatorReportReply
	}
	var result struct {
		Notification string `json:"notification"`
	}
	decoder := json.NewDecoder(strings.NewReader(jsonTail[lastBegin+len(begin)+1:]))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil {
		return "", errCoordinatorReportReply
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return "", errCoordinatorReportReply
	}
	reply := result.Notification
	if len(reply) > coordinatorReportLimit || !utf8.ValidString(reply) || strings.ContainsFunc(reply, func(r rune) bool {
		return unicode.IsControl(r) && r != '\r' && r != '\n' && r != '\t'
	}) {
		return "", errCoordinatorReportReply
	}
	if collapsed := strings.Join(strings.Fields(reply), " "); collapsed != "" {
		return collapsed, nil
	}
	return "", errCoordinatorReportReply
}
