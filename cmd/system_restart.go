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
	log "github.com/sirupsen/logrus"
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

// restartHomeAssistant is replaced by tests, which cannot wait out the request timeout.
var restartHomeAssistant = client.RestAPI.Restart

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

	if err := restartHomeAssistant(restClient); err != nil {
		// An unanswered request may still restart Home Assistant; waiting tells.
		var apiErr *client.APIError
		if restartNoWait || !errors.As(err, &apiErr) || apiErr.Category != "unknown_outcome" {
			return err
		}
	}

	message := "Restart initiated."
	if !restartNoWait {
		signalCtx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
		defer stop()
		ctx, cancel := context.WithTimeout(signalCtx, restartTimeout)
		defer cancel()
		recoveryMode, err := waitForRestart(ctx, ws.Disconnected())
		if err != nil {
			return restartUnconfirmedError(err, restartTimeout)
		}
		message = "Home Assistant restarted and is running."
		if recoveryMode {
			message = "Home Assistant restarted into recovery mode."
			noteWarning("Home Assistant is in recovery mode and did not load your configuration. Check 'hab system logs'.")
		}
	}

	output.PrintSuccessWithContext(nil, textMode, message, output.EnvelopeContext{Operation: "restart", ResourceType: "system"})
	return nil
}

// waitForRestart returns once the old instance is gone and a new one has
// finished starting, saying whether that one is in recovery mode. It only
// returns an error when ctx ends.
func waitForRestart(ctx context.Context, oldInstanceGone <-chan struct{}) (recoveryMode bool, err error) {
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case <-oldInstanceGone:
	}
	for {
		if running, recoveryMode := homeAssistantRunning(ctx); running {
			return recoveryMode, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(restartPollInterval):
		}
	}
}

func homeAssistantRunning(ctx context.Context) (running, recoveryMode bool) {
	config, err := polledConfig(ctx)
	if err != nil {
		// Expected while it boots; --verbose shows a cause that will not pass.
		log.WithError(err).Debug("Home Assistant is not back yet")
	}
	return config["state"] == "RUNNING", config["recovery_mode"] == true
}

// polledConfig connects once and returns get_config of whatever answers.
func polledConfig(ctx context.Context) (map[string]any, error) {
	creds, err := getCredentials()
	if err != nil {
		return nil, err
	}
	ws := client.NewWebSocketClient(creds.URL, creds.AccessToken)
	// This is polled already, so the connect does not retry on its own.
	if err := ws.ConnectOnce(ctx); err != nil {
		return nil, err
	}
	defer func() { _ = ws.Close() }()
	// A booting instance may drop the connection without answering; ask again soon.
	ws.Timeout = 10 * time.Second
	result, err := ws.SendCommandContext(ctx, "get_config", nil)
	config, _ := result.(map[string]any)
	return config, err
}

func restartUnconfirmedError(cause error, timeout time.Duration) error {
	if errors.Is(cause, context.Canceled) {
		return client.RestartUnconfirmed(client.ErrCodeCancelled, "The restart was requested, but waiting for Home Assistant was cancelled.")
	}
	return client.RestartUnconfirmed(client.ErrCodeTimeout, fmt.Sprintf("The restart was requested, but Home Assistant was not confirmed to be running again within %s.", timeout))
}
