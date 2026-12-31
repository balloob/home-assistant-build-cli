package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"time"

	"github.com/home-assistant/hab/client"
	"github.com/spf13/cobra"
)

// Home Assistant gives up on an MCP request after 60 seconds.
const mcpTimeout = 60 * time.Second

var mcpCmd = &cobra.Command{
	Use:   "mcp",
	Short: "Use the tools of Home Assistant's MCP server",
	Long: `Find and call the tools that Home Assistant offers over the Model Context
Protocol, with the login hab already has. Integrations add tools there, as do
the MCP servers Home Assistant connects to, so check it for tasks that have
no dedicated hab command.

Requires Home Assistant 2025.11 or later with the "Model Context Protocol
Server" integration. Its options choose which AI tool sets the tools come
from, and whether an administrator account is needed. --api uses one set by ID
instead (2026.8 or later), skips the integration's Read-only option, and needs
an administrator for every set except Device control (assist). 'hab ws call
llm/api/list' lists the IDs (2026.9 or later). The homeassistant set, whose
tools the examples call, needs 2026.11.

Home Assistant marks each tool's side effect from 2026.10. Older releases mark
none, so every tool counts as destructive there. Tools of connected MCP
servers carry the marks those servers declare.`,
	GroupID: "other",
}

func init() {
	rootCmd.AddCommand(mcpCmd)
	mcpCmd.AddCommand(newMCPListCommand(), newMCPGetCommand(), newMCPCallCommand())
}

// registerMCPFlags adds the flags every mcp command takes.
func registerMCPFlags(cmd *cobra.Command, api *string, timeout *time.Duration) {
	cmd.Flags().StringVar(api, "api", "", "Use one tool set by ID, such as assist or homeassistant (default: what the integration exposes)")
	cmd.Flags().DurationVar(timeout, "timeout", mcpTimeout, "Maximum time to wait for the tool list and for the call (Home Assistant gives up after 60s)")
}

func annotateMCPCommand(cmd *cobra.Command, sideEffect string) {
	mergeSchemaAnnotation(cmd, SchemaAnnotation{
		SideEffect:   sideEffect,
		OutputMode:   "json_envelope",
		Capabilities: []string{"auth", "http"},
		ResourceType: "mcp_tool",
		GuideTopic:   "management",
		InputSources: []string{"args", "flags"},
	})
}

func newMCPClient(api string, timeout time.Duration) (*client.MCPClient, error) {
	if timeout <= 0 {
		return nil, inputErrorf("--timeout must be positive")
	}
	if api != "" {
		if err := validateAPIPathSegment(api); err != nil {
			return nil, inputErrorf("invalid --api; use a tool set ID such as assist or homeassistant")
		}
	}
	creds, err := getCredentials()
	if err != nil || creds == nil {
		return nil, err
	}
	noteTransport("http")
	return &client.MCPClient{BaseURL: creds.URL, Token: creds.AccessToken, API: api, Version: Version}, nil
}

// mcpContext limits one request, so time spent at a prompt does not count.
func mcpContext(cmd *cobra.Command, timeout time.Duration) (context.Context, func()) {
	signalCtx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
	ctx, cancel := context.WithTimeout(signalCtx, timeout)
	return ctx, func() { cancel(); stop() }
}

func listMCPTools(cmd *cobra.Command, c *client.MCPClient, timeout time.Duration) ([]client.MCPTool, error) {
	ctx, done := mcpContext(cmd, timeout)
	defer done()
	return c.ListTools(ctx)
}

// findMCPTool looks a tool up by name: the server has no request for one tool.
func findMCPTool(cmd *cobra.Command, c *client.MCPClient, name string, timeout time.Duration) (client.MCPTool, error) {
	tools, err := listMCPTools(cmd, c, timeout)
	if err != nil {
		return client.MCPTool{}, err
	}
	i := slices.IndexFunc(tools, func(t client.MCPTool) bool { return t.Name == name })
	if i < 0 {
		return client.MCPTool{}, &client.APIError{
			Code:              client.ErrCodeNotFound,
			Message:           fmt.Sprintf("no MCP tool named %q", name),
			SuggestedFix:      "Search for the exact name. The integration's options choose which tools it offers; 'hab mcp --help' explains.",
			SuggestedCommands: mcpSuggestion(c, "hab mcp list --search <words> --json"),
		}
	}
	return tools[i], nil
}

// mcpSuggestion keeps a suggested command on the tool set that was asked.
func mcpSuggestion(c *client.MCPClient, command string) []string {
	if c.API != "" {
		command += " --api " + c.API
	}
	return []string{command}
}
