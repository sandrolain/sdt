//go:build unix

package cmd

import (
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/sandrolain/sdt/internal/delegation"
	"github.com/spf13/cobra"
)

var (
	agentCoordinatorTimerCmd       = &cobra.Command{Use: "timer", Short: "Manage project-local one-shot delegation timers"}
	agentCoordinatorTimerCreateCmd = &cobra.Command{
		Use: "create", Short: "Schedule one authorized task assignment at an RFC3339 instant",
		Args: cobra.NoArgs, RunE: runAgentCoordinatorTimerCreate,
	}
	agentCoordinatorTimerListCmd = &cobra.Command{
		Use: useList, Short: "Inspect project-local delegation timers",
		Args: cobra.NoArgs, RunE: runAgentCoordinatorTimerList,
	}
	agentCoordinatorTimerCancelCmd = &cobra.Command{
		Use: "cancel", Short: "Cancel a timer before its event is published",
		Args: cobra.NoArgs, RunE: runAgentCoordinatorTimerCancel,
	}
)

func init() {
	agentCoordinatorTimerCreateCmd.Flags().String("id", "", "Stable project-local timer ID")
	agentCoordinatorTimerCreateCmd.Flags().String("due-at", "", "Absolute due instant with an RFC3339 UTC offset")
	agentCoordinatorTimerCreateCmd.Flags().String("work-id", "", "Eligible checklist assignment ID in the active plan phase")
	agentCoordinatorTimerCreateCmd.Flags().String("role", "", "Authorized delegation role for the assignment")
	agentCoordinatorTimerCancelCmd.Flags().String("id", "", "Timer ID")
	agentCoordinatorTimerCmd.AddCommand(agentCoordinatorTimerCreateCmd, agentCoordinatorTimerListCmd, agentCoordinatorTimerCancelCmd)
	agentCoordinatorCmd.AddCommand(agentCoordinatorTimerCmd)
}

func runAgentCoordinatorTimerCreate(cmd *cobra.Command, _ []string) error {
	cfg, root, store, err := coordinatorProject()
	if err != nil {
		return err
	}
	if len(cfg.Agent.Command) == 0 || strings.TrimSpace(cfg.Agent.Command[0]) == "" {
		return fmt.Errorf("coordinator service requires agent.command in .sdt.yaml")
	}
	if _, err := exec.LookPath(cfg.Agent.Command[0]); err != nil {
		return fmt.Errorf("configured agent executable is unavailable: %w", err)
	}
	if err := validateDelegationConfig(cfg.Delegation); err != nil {
		return err
	}
	id := strings.TrimSpace(getStringFlag(cmd, "id", true))
	dueRaw := strings.TrimSpace(getStringFlag(cmd, "due-at", true))
	workID := strings.TrimSpace(getStringFlag(cmd, "work-id", true))
	role := strings.TrimSpace(getStringFlag(cmd, "role", true))
	dueAt, err := time.Parse(time.RFC3339, dueRaw)
	if err != nil {
		return fmt.Errorf("due-at must be an RFC3339 timestamp with a UTC offset")
	}
	if err := validateCoordinatorTimerTimestamp(dueRaw); err != nil {
		return err
	}
	roles := coordinatorConfiguredRoles(cfg.Delegation)
	scope, err := coordinatorProjectScope(root, roles)
	if err != nil {
		return err
	}
	if _, ok := scope.Items[workID]; !ok {
		return fmt.Errorf("assignment %q is not eligible in the current approved plan phase", workID)
	}
	timer, err := store.CreateCoordinatorTimer(delegation.CoordinatorTimer{
		ID: id, DueAt: dueAt, WorkID: workID, Role: role,
	}, scope, time.Now().UTC())
	if err != nil {
		return err
	}
	message := fmt.Sprintf("Timer %s is %s for %s.\n", timer.ID, timer.Status, timer.DueAt.Format(time.RFC3339Nano))
	if timer.Status == delegation.CoordinatorTimerPublished {
		message += fmt.Sprintf("Its event is %s.\n", timer.EventID)
	}
	if timer.Status == delegation.CoordinatorTimerCancelled || timer.Status == delegation.CoordinatorTimerRejected {
		message += "Timer IDs are retained and cannot be reused; create a new timer with a new ID.\n"
	}
	if timer.Status == delegation.CoordinatorTimerScheduled && store.ReadCoordinatorBrokerHealth().Status != delegation.CoordinatorBrokerRunning {
		message += "The coordinator broker is not running; start it with `sdt agent coordinator broker start` to publish due timers.\n"
	}
	return outputAction(cmd, message, timer)
}

func validateCoordinatorTimerTimestamp(value string) error {
	// time.Parse also accepts a one-digit clock hour and a comma fraction separator.
	if len(value) < 20 || value[13] != ':' || strings.Contains(value, ",") {
		return fmt.Errorf("due-at must be an RFC3339 timestamp with a two-digit clock hour and a dot before fractional seconds")
	}
	index := strings.LastIndexAny(value[19:], "+-")
	if index < 0 {
		return nil // A parsed Z timestamp has no numeric offset to bound.
	}
	index += 19
	zone := value[index:]
	if len(zone) != 6 || zone[3] != ':' {
		return fmt.Errorf("due-at must use an RFC3339 UTC offset in ±HH:MM form")
	}
	for _, digit := range []byte{zone[1], zone[2], zone[4], zone[5]} {
		if digit < '0' || digit > '9' {
			return fmt.Errorf("due-at must use an RFC3339 UTC offset in ±HH:MM form")
		}
	}
	hours := int(zone[1]-'0')*10 + int(zone[2]-'0')
	minutes := int(zone[4]-'0')*10 + int(zone[5]-'0')
	if hours > 23 || minutes > 59 {
		return fmt.Errorf("due-at offset %q is out of range; RFC3339 allows hours 00–23 and minutes 00–59", zone)
	}
	return nil
}

func runAgentCoordinatorTimerList(cmd *cobra.Command, _ []string) error {
	_, _, store, err := coordinatorProject()
	if err != nil {
		return err
	}
	timers, err := store.CoordinatorTimers()
	if err != nil {
		return err
	}
	if getFormat(cmd) == formatText {
		var output strings.Builder
		for _, timer := range timers {
			fmt.Fprintf(&output, "%s %s due_at=%s target=%s#%s/%s role=%s", timer.ID, timer.Status,
				timer.DueAt.Format(time.RFC3339Nano), timer.Plan, timer.Phase, timer.WorkID, timer.Role)
			if timer.EventID != "" {
				fmt.Fprintf(&output, " event=%s", timer.EventID)
			}
			if timer.LastError != "" {
				fmt.Fprintf(&output, " reason=%q", timer.LastError)
			}
			output.WriteByte('\n')
		}
		outputString(cmd, output.String())
		return nil
	}
	return outputTask(cmd, timers)
}

func runAgentCoordinatorTimerCancel(cmd *cobra.Command, _ []string) error {
	_, _, store, err := coordinatorProject()
	if err != nil {
		return err
	}
	id := strings.TrimSpace(getStringFlag(cmd, "id", true))
	timer, err := store.CancelCoordinatorTimer(id, time.Now().UTC())
	if err != nil {
		return err
	}
	message := fmt.Sprintf("Timer %s is %s.\n", timer.ID, timer.Status)
	if timer.Status == delegation.CoordinatorTimerPublished {
		message += fmt.Sprintf("Its event is %s; use existing task controls for downstream cancellation.\n", timer.EventID)
	}
	return outputAction(cmd, message, timer)
}
