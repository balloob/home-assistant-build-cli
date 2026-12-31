package cmd

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/home-assistant/hab/client"
	"github.com/home-assistant/hab/internal/redact"
	"github.com/home-assistant/hab/output"
	"github.com/spf13/cobra"
)

func newMCPCallCommand() *cobra.Command {
	f := &managementFlags{}
	var api string
	cmd := &cobra.Command{
		Use:   "call <tool>",
		Short: "Call an MCP tool",
		Long: `Call one MCP tool and print what it answers: as "data" in JSON output, and as
plain text or indented JSON in text output. A tool that reports an error fails
the command.

--data or --file (- for stdin) gives the tool's arguments as a JSON or YAML
object; 'hab mcp get <tool>' shows which it takes. Arguments are sent as
given: short IDs are not expanded.

A tool that Home Assistant marks as destructive asks for confirmation; pass
--force to skip it. Before Home Assistant 2026.10 no tool is marked, so every
tool asks. --plan previews the call without making it; with --json it shows
the tool's side effect.

The call is sent once and never retried. Unless the tool only reads, a lost
connection or a --timeout leaves the outcome unknown.`,
		Example: `  hab mcp call homeassistant__render_template --data '{"template":"{{ states(\"sun.sun\") }}"}' --json
  hab mcp call homeassistant__call_action --file arguments.json --force`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, arguments, err := prepareManagementRequest(managementSpec{Input: true}, f, nil)
			if err != nil {
				return err
			}
			c, err := newMCPClient(api, f.timeout)
			if err != nil {
				return err
			}
			// Home Assistant's own marking decides what needs confirmation.
			tool, err := findMCPTool(cmd, c, args[0], f.timeout)
			if err != nil {
				return err
			}
			effect := tool.SideEffect()
			textMode := getTextMode()
			if planRequested(f.plan, f.dryRun) {
				printMutationPlan(MutationPlan{
					WouldChange:          effect != "read",
					Target:               map[string]any{"tool": tool.Name, "side_effect": effect},
					Inputs:               map[string]any{"arguments": redact.Hidden},
					Steps:                []string{fmt.Sprintf("Call the MCP tool %s.", tool.Name)},
					RequiresConfirmation: effect == "destructive" && !f.force,
				}, textMode, "mcp_tool")
				return nil
			}
			if effect == "destructive" {
				if err := confirmAction(f.force, fmt.Sprintf("Call %s, which is marked destructive?", tool.Name), "mcp call"); err != nil {
					return err
				}
			}
			ctx, done := mcpContext(cmd, f.timeout)
			defer done()
			result, err := c.CallTool(ctx, tool.Name, arguments)
			if err != nil {
				if effect != "read" {
					return managementMutationError(err)
				}
				return err
			}
			data := result.Data()
			if result.IsError {
				return mcpToolError(c, tool.Name, data)
			}
			if !textMode {
				output.PrintOutputWithContext(data, false, "", output.EnvelopeContext{Operation: "call", ResourceType: "mcp_tool"})
				return nil
			}
			if text, ok := data.(string); ok {
				fmt.Println(text)
				return nil
			}
			return printIndentedJSON(data)
		},
	}
	f.input.Register(cmd)
	registerMCPFlags(cmd, &api, &f.timeout)
	registerMutationPlanFlags(cmd, &f.plan, &f.dryRun)
	cmd.Flags().BoolVar(&f.force, "force", false, "Skip the confirmation of a destructive tool")
	annotateMCPCommand(cmd, "destructive")
	mergeSchemaAnnotation(cmd, SchemaAnnotation{
		InputSources:  []string{"args", "flags", "data", "file", "stdin"},
		PayloadSchema: &SchemaObjectContract{Type: "object", Open: true, Description: "The tool's arguments, as 'hab mcp get <tool>' describes them."},
	})
	return cmd
}

// mcpToolError reports what a failed tool answered. Text mode prints only the
// message, so it carries the start of the answer.
func mcpToolError(c *client.MCPClient, name string, data any) error {
	detail, ok := data.(string)
	if !ok {
		encoded, err := json.Marshal(data)
		if err != nil {
			return err
		}
		detail = string(encoded)
	}
	if len(detail) > 1000 {
		detail = strings.ToValidUTF8(detail[:1000], "") + "…"
	}
	return &client.APIError{
		Code:              client.ErrCodeAPIError,
		Message:           fmt.Sprintf("tool %s failed: %s", name, detail),
		Details:           map[string]any{"result": data},
		SuggestedFix:      "Check the arguments against the tool's input schema. If the tool writes, check the state before retrying.",
		SuggestedCommands: mcpSuggestion(c, "hab mcp get "+name+" --json"),
	}
}
