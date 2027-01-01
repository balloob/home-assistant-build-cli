package cmd

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/home-assistant/hab/client"
	"github.com/home-assistant/hab/output"
	"github.com/spf13/cobra"
)

// Tool descriptions run to whole paragraphs, and there are many tools.
const mcpSummaryRunes = 200

func newMCPListCommand() *cobra.Command {
	var (
		api, search string
		timeout     time.Duration
		flags       *ListFlags
	)
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the MCP tools",
		Long: `List the MCP tools with their side effect (read, write or destructive) and
the first sentence of their description. 'hab mcp get <tool>' shows the rest.

--search keeps the tools whose name, title or description contains every word.`,
		Example: `  hab mcp list --search "sidebar" --json
  hab mcp list --brief --api assist`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := newMCPClient(api, timeout)
			if err != nil {
				return err
			}
			tools, err := listMCPTools(cmd, c, timeout)
			if err != nil {
				return err
			}
			items := mcpListItems(tools, search, flags.Brief)
			textMode := getTextMode()
			if flags.RenderCount(len(items), textMode) {
				return nil
			}
			items = flags.ApplyLimitMap(items)
			if !textMode {
				output.PrintOutputWithContext(items, false, "", output.EnvelopeContext{Operation: "list", ResourceType: "mcp_tool"})
				return nil
			}
			// Text tables cut long tool names, which are needed to call them.
			if len(items) == 0 {
				fmt.Println("No items.")
			}
			for _, item := range items {
				line := fmt.Sprintf("%s (%s)", item["name"], item["side_effect"])
				if description, ok := item["description"]; ok {
					line += fmt.Sprintf(": %s", description)
				}
				fmt.Println(line)
			}
			return nil
		},
	}
	registerMCPFlags(cmd, &api, &timeout)
	cmd.Flags().StringVar(&search, "search", "", "Only tools whose name, title or description contains every word")
	flags = RegisterListFlags(cmd, "name")
	cmd.Flags().Lookup("brief").Usage = "Return names and side effects only"
	annotateMCPCommand(cmd, "read")
	return cmd
}

func mcpListItems(tools []client.MCPTool, search string, brief bool) []map[string]any {
	words := strings.Fields(strings.ToLower(search))
	items := []map[string]any{}
	for _, tool := range tools {
		text := strings.ToLower(tool.Name + " " + tool.Title + " " + tool.Description)
		if slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(text, word) }) {
			continue
		}
		item := map[string]any{"name": tool.Name, "side_effect": tool.SideEffect()}
		if !brief {
			item["description"] = summarizeMCPDescription(tool.Description)
		}
		items = append(items, item)
	}
	slices.SortFunc(items, func(a, b map[string]any) int {
		return cmp.Compare(a["name"].(string), b["name"].(string))
	})
	return items
}

// summarizeMCPDescription keeps the first sentence of the first line.
func summarizeMCPDescription(description string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(description), "\n")
	if sentence, _, ok := strings.Cut(line, ". "); ok {
		line = sentence + "."
	}
	if runes := []rune(line); len(runes) > mcpSummaryRunes {
		line = string(runes[:mcpSummaryRunes]) + "…"
	}
	return line
}
