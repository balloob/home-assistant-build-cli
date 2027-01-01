package cmd

import (
	"time"

	"github.com/home-assistant/hab/output"
	"github.com/spf13/cobra"
)

func newMCPGetCommand() *cobra.Command {
	var (
		api     string
		timeout time.Duration
	)
	cmd := &cobra.Command{
		Use:   "get <tool>",
		Short: "Show a tool's description and arguments",
		Long: `Show one MCP tool: its full description, its side effect, and the JSON
Schema of its arguments. Read it before 'hab mcp call'.`,
		Example: `  hab mcp get homeassistant__render_template --json`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := newMCPClient(api, timeout)
			if err != nil {
				return err
			}
			tool, err := findMCPTool(cmd, c, args[0], timeout)
			if err != nil {
				return err
			}
			data := map[string]any{
				"name":         tool.Name,
				"title":        tool.Title,
				"description":  tool.Description,
				"side_effect":  tool.SideEffect(),
				"input_schema": tool.InputSchema,
			}
			if getTextMode() {
				return printIndentedJSON(data)
			}
			output.PrintOutputWithContext(data, false, "", output.EnvelopeContext{Operation: "get", ResourceType: "mcp_tool"})
			return nil
		},
	}
	registerMCPFlags(cmd, &api, &timeout)
	annotateMCPCommand(cmd, "read")
	return cmd
}
