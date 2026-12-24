package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"time"

	"github.com/home-assistant/hab/client"
	"github.com/home-assistant/hab/output"
	"github.com/spf13/cobra"
)

var (
	restartForce   bool
	restartPlan    bool
	restartDryRun  bool
	restartNoWait  bool
	restartTimeout time.Duration
)

// restartPollInterval is the pause between checks of whether Home Assistant is back.
var restartPollInterval = 2 * time.Second

var systemRestartCmd = &cobra.Command{
	Use:   "restart",
	Short: "Restart Home Assistant",
	Long: `Restart the Home Assistant core and wait until it is running again.

The command waits for Home Assistant to close its connection, then for it to
report that it has finished starting. Use --no-wait to return as soon as the
restart is requested.`,
	RunE: runSystemRestart,
}

func init() {
	systemCmd.AddCommand(systemRestartCmd)
	systemRestartCmd.Flags().BoolVarP(&restartForce, "force", "f", false, "Skip confirmation")
	systemRestartCmd.Flags().BoolVar(&restartNoWait, "no-wait", false, "Return once the restart is requested")
	systemRestartCmd.Flags().DurationVar(&restartTimeout, "timeout", 5*time.Minute, "Maximum time to wait for Home Assistant to be running again")
	registerMutationPlanFlags(systemRestartCmd, &restartPlan, &restartDryRun)
	mergeSchemaAnnotation(systemRestartCmd, SchemaAnnotation{
		SideEffect:   "destructive",
		OutputMode:   "json_envelope",
		Capabilities: []string{"auth", "rest", "ws"},
		ResourceType: "system",
		InputSources: []string{"flags"},
	})
}

func runSystemRestart(cmd *cobra.Command, args []string) error {
	textMode := getTextMode()

	if restartTimeout <= 0 {
		return fmt.Errorf("--timeout must be positive")
	}

	if planRequested(restartPlan, restartDryRun) {
		steps := []string{
			"Open a WebSocket connection to check that Home Assistant is reachable.",
			"Call the Home Assistant restart action.",
		}
		if !restartNoWait {
			steps = append(steps, "Wait for the connection to close, then for Home Assistant to report that it is running.")
		}
		printMutationPlan(MutationPlan{
			WouldChange: true,
			Target: map[string]any{
				"resource": "system",
				"action":   "restart",
			},
			Steps: steps,
			Risks: []string{
				"Restart interrupts active automations, integrations, and API availability briefly.",
			},
			RequiresConfirmation: !restartForce,
			VerificationCommands: []string{
				"hab system health --json",
			},
		}, textMode, "system")
		return nil
	}

	if err := confirmAction(restartForce, "This will restart Home Assistant. Continue?", "restart system"); err != nil {
		return err
	}

	restClient, err := getRESTClient()
	if err != nil {
		return err
	}

	// Connected before the restart: it shows that Home Assistant was reachable,
	// so a gateway error from the restart call comes from the restart, and it
	// closes when this instance stops, so it cannot pass for the new one.
	ws, err := getWSClientContext(cmd.Context())
	if err != nil {
		return err
	}
	defer func() { _ = ws.Close() }()

	if err := restClient.Restart(); err != nil {
		return err
	}

	message := "Restart initiated."
	if !restartNoWait {
		signalCtx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
		defer stop()
		ctx, cancel := context.WithTimeout(signalCtx, restartTimeout)
		defer cancel()
		if err := waitForRestart(ctx, ws.Disconnected()); err != nil {
			return restartUnconfirmedError(err, restartTimeout)
		}
		message = "Home Assistant restarted and is running."
	}

	output.PrintSuccessWithContext(nil, textMode, message, output.EnvelopeContext{Operation: "restart", ResourceType: "system"})
	return nil
}

// waitForRestart returns once the old instance is gone and a new one has
// finished starting. It only returns an error when ctx ends.
func waitForRestart(ctx context.Context, oldInstanceGone <-chan struct{}) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-oldInstanceGone:
	}
	for !homeAssistantRunning(ctx) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(restartPollInterval):
		}
	}
	return nil
}

func homeAssistantRunning(ctx context.Context) bool {
	ws, err := getWSClientContext(ctx)
	if err != nil {
		return false
	}
	defer func() { _ = ws.Close() }()
	// A booting instance may drop the connection without answering; ask again soon.
	ws.Timeout = 10 * time.Second
	result, err := ws.SendCommandContext(ctx, "get_config", nil)
	config, ok := result.(map[string]any)
	return err == nil && ok && config["state"] == "RUNNING"
}

// restartUnconfirmedError is not retryable: retrying would restart Home Assistant again.
func restartUnconfirmedError(cause error, timeout time.Duration) error {
	code := client.ErrCodeTimeout
	message := fmt.Sprintf("The restart was requested, but Home Assistant was not confirmed to be running again within %s.", timeout)
	if errors.Is(cause, context.Canceled) {
		code = client.ErrCodeCancelled
		message = "The restart was requested, but waiting for Home Assistant was cancelled."
	}
	return &client.APIError{
		Code:              code,
		Message:           message,
		Category:          "unknown_outcome",
		Details:           map[string]any{"retryable": false},
		SuggestedFix:      "Do not restart again. Check 'hab system health --json' until it answers, then the Home Assistant logs.",
		SuggestedCommands: []string{"hab system health --json", "hab system logs"},
	}
}
