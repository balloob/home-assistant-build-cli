package cmd

import (
	"strings"

	"github.com/home-assistant/hab/client"
	"github.com/spf13/cobra"
)

const (
	scriptConfigPrefix     = "config/script/config/"
	scriptGroupCommands    = groupCommands
	scriptGroupSubcommands = groupSubcommands
)

var scriptCmd = &cobra.Command{
	Use:     "script",
	Short:   "Manage scripts",
	Long:    `Create, update, delete, and run scripts.`,
	GroupID: "automation",
}

// resolveScriptConfigID strips the "script." prefix from an entity ID
// to obtain the internal config ID used by the REST API.
func resolveScriptConfigID(_ client.RestAPI, rawID string) (string, error) {
	return strings.TrimPrefix(rawID, "script."), nil
}

func init() {
	rootCmd.AddCommand(scriptCmd)

	scriptCmd.AddGroup(
		&cobra.Group{ID: scriptGroupCommands, Title: "Commands:"},
		&cobra.Group{ID: scriptGroupSubcommands, Title: "Subcommands:"},
	)

	RegisterConfigResourceCRUD(ConfigResourceConfig{
		ParentCmd:    scriptCmd,
		ResourceName: "script",
		APIPrefix:    scriptConfigPrefix,
		IDFlagName:   "script",
		ResolveID:    resolveScriptConfigID,
		GroupID:      scriptGroupCommands,
	})

	RegisterSubComponentCRUD(SubComponentConfig{
		ParentCmd:       scriptCmd,
		ParentName:      "script",
		ComponentName:   "action",
		ComponentPlural: "actions",
		ConfigKeys:      []string{"sequence"},
		DefaultKey:      "sequence",
		APIBasePath:     scriptConfigPrefix,
		ResolveID:       resolveScriptConfigID,
		ParentFlagName:  "script",
		GroupID:         scriptGroupSubcommands,
	})
}
