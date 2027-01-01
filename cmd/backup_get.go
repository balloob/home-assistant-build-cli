package cmd

import (
	"fmt"

	"github.com/home-assistant/hab/output"
	"github.com/spf13/cobra"
)

var backupGetCmd = &cobra.Command{
	Use:   "get <backup_id>",
	Short: "Get backup details",
	Long: `Get detailed information for a backup by ID.

The details carry the add-on and folder lists; app_count, folder_count and type
are added so the scope of a backup can be checked after 'hab backup create'.
type is judged by content — full when the backup holds the configuration, every
installed add-on and every folder — because the Supervisor labels a backup by
the API path it came through, and Home Assistant always uses the partial one;
its own label is reported beside as supervisor_type.`,
	Args: cobra.ExactArgs(1),
	RunE: runBackupGet,
}

func init() {
	backupCmd.AddCommand(backupGetCmd)
}

// supervisorInventory is the slice of the WebSocket client that reaches the
// Supervisor through Home Assistant's proxy.
type supervisorInventory interface {
	SendCommand(cmdType string, params map[string]interface{}) (interface{}, error)
}

func runBackupGet(cmd *cobra.Command, args []string) error {
	backupID := args[0]
	textMode := getTextMode()

	ws, err := getWSClient()
	if err != nil {
		return err
	}
	defer ws.Close()

	result, err := ws.BackupDetails(backupID)
	if err != nil {
		return err
	}

	if backup, ok := result["backup"].(map[string]interface{}); ok {
		annotateBackupScope(backup, ws)
		output.PrintOutput(backup, textMode, "")
		return nil
	}

	output.PrintOutput(result, textMode, "")
	return nil
}

// allSupervisorFolders is defined with backup create: the four folders a
// Supervised installation can back up.

// annotateBackupScope adds the facts a reader needs to judge what a backup
// holds: how many add-ons and folders, and its type. Core's backup/details
// lists the add-ons and folders but carries no type, and the Supervisor's own
// label follows the API path a backup came through, not its content — a
// backup with everything in it is still "partial" if Home Assistant asked for
// it through the partial endpoint, which it always does. So the type is judged
// by content: full when the configuration, every installed add-on and every
// folder are in it. Without a Supervisor to ask, both are left unknown.
func annotateBackupScope(backup map[string]interface{}, ws supervisorInventory) {
	addons, _ := backup["addons"].([]interface{})
	folders, _ := backup["folders"].([]interface{})
	backup["app_count"] = len(addons)
	backup["folder_count"] = len(folders)

	storedType, installed, err := supervisorBackupFacts(ws, backup["backup_id"])
	if err != nil {
		backup["type"] = "unknown"
		return
	}
	backup["supervisor_type"] = storedType

	inBackup := map[string]bool{}
	for _, item := range addons {
		if addon, ok := item.(map[string]interface{}); ok {
			if slug, _ := addon["slug"].(string); slug != "" {
				inBackup[slug] = true
			}
		}
	}
	for _, item := range folders {
		if folder, ok := item.(string); ok {
			inBackup[folder] = true
		}
	}
	homeassistant, _ := backup["homeassistant_included"].(bool)
	backupType := "full"
	if !homeassistant {
		backupType = "partial"
	}
	for _, slug := range append(installed, allSupervisorFolders...) {
		if !inBackup[slug] {
			backupType = "partial"
			break
		}
	}
	backup["type"] = backupType
}

// supervisorBackupFacts returns the type the Supervisor recorded for a backup
// ("" when it does not know it) and the slugs of every installed add-on.
func supervisorBackupFacts(ws supervisorInventory, backupID any) (string, []string, error) {
	stored := ""
	if id, ok := backupID.(string); ok && id != "" {
		result, err := ws.SendCommand("supervisor/api", map[string]interface{}{
			"endpoint": "/backups/info",
			"method":   "get",
		})
		if err != nil {
			return "", nil, err
		}
		if top, ok := result.(map[string]interface{}); ok {
			backups, _ := top["backups"].([]interface{})
			for _, item := range backups {
				backup, _ := item.(map[string]interface{})
				if slug, _ := backup["slug"].(string); slug == id {
					stored, _ = backup["type"].(string)
					break
				}
			}
		}
	}
	result, err := ws.SendCommand("supervisor/api", map[string]interface{}{
		"endpoint": "/addons",
		"method":   "get",
	})
	if err != nil {
		return "", nil, err
	}
	top, ok := result.(map[string]interface{})
	if !ok {
		return "", nil, fmt.Errorf("unexpected reply from /addons")
	}
	rawAddons, _ := top["addons"].([]interface{})
	installed := make([]string, 0, len(rawAddons))
	for _, item := range rawAddons {
		if addon, ok := item.(map[string]interface{}); ok {
			if slug, _ := addon["slug"].(string); slug != "" {
				installed = append(installed, slug)
			}
		}
	}
	return stored, installed, nil
}
