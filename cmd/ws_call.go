package cmd

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/home-assistant/hab/client"
	"github.com/home-assistant/hab/internal/redact"
	"github.com/home-assistant/hab/output"
	"github.com/spf13/cobra"
)

func init() {
	wsCmd.AddCommand(newWSCallCommand())
}

func newWSCallCommand() *cobra.Command {
	f := &managementFlags{}
	cmd := &cobra.Command{
		Use:   "call <type>",
		Short: "Send a WebSocket command and print its result",
		Long: `Send one WebSocket command with the saved credentials and print its result.
Use it for commands that have no dedicated hab command, such as the ones
behind the ZHA, Z-Wave JS and Matter panels.

Prefer a dedicated command when one exists. A command can change state or
delete data, and hab does not ask for confirmation, because Home Assistant
does not mark which commands write. Preview with --plan.

--data or --file (- for stdin) gives the command's fields as a JSON or YAML
object, without "type" and "id", which hab sets. Fields are sent as given:
short IDs are not expanded.

The result is printed unchanged, as "data" in JSON output and as indented
JSON in text output. For a subscription command only the first result is
printed; events are not collected.

The command is sent once and never retried. If the connection drops, or
--timeout elapses after it was sent, the outcome is unknown.`,
		Example: `  hab ws call get_config
  hab ws call camera/capabilities --data '{"entity_id":"camera.front"}' --json
  hab ws call zha/devices`,
		Args:        cobra.ExactArgs(1),
		Annotations: map[string]string{"hab.local_preview": "true"},
		RunE: func(cmd *cobra.Command, args []string) error {
			spec := managementSpec{Transport: "ws", Endpoint: args[0], Input: true, Effect: "write"}
			commandType, data, err := prepareManagementRequest(spec, f, nil)
			if err != nil {
				return err
			}
			textMode := getTextMode()
			if planRequested(f.plan, f.dryRun) {
				printMutationPlan(MutationPlan{
					WouldChange: true,
					Target:      map[string]any{"type": commandType},
					Inputs:      map[string]any{"payload": redact.Hidden},
					Steps:       []string{fmt.Sprintf("Send the WebSocket command %s.", commandType)},
				}, textMode, "ws")
				return nil
			}
			result, err := executeManagementRequest(cmd, spec, commandType, data, f.timeout)
			if err != nil {
				return err
			}
			if !textMode {
				output.PrintOutput(result, false, "")
				return nil
			}
			// Text tables cut columns, rows and nested values.
			encoder := json.NewEncoder(os.Stdout)
			encoder.SetEscapeHTML(false)
			encoder.SetIndent("", "  ")
			return encoder.Encode(result)
		},
	}
	f.input.Register(cmd)
	cmd.Flags().DurationVar(&f.timeout, "timeout", client.DefaultTimeout, "Maximum time to wait for the command")
	registerMutationPlanFlags(cmd, &f.plan, &f.dryRun)
	mergeSchemaAnnotation(cmd, SchemaAnnotation{
		SideEffect:    "write",
		OutputMode:    "json_envelope",
		Capabilities:  []string{"auth", "ws"},
		GuideTopic:    "management",
		InputSources:  []string{"args", "flags", "data", "file", "stdin"},
		PayloadSchema: &SchemaObjectContract{Type: "object", Open: true, Description: "Fields of the WebSocket command, without type and id. Home Assistant validates them."},
	})
	return cmd
}
