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
(full or partial, as the Supervisor records it) are added so the scope of a
backup can be checked after 'hab backup create'.`,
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

// supervisorBackupType returns the type the Supervisor recorded for a backup
// (full or partial), "" when the backup is not in its list.
func supervisorBackupType(ws supervisorInventory, backupID string) (string, error) {
	result, err := ws.SendCommand("supervisor/api", map[string]interface{}{
		"endpoint": "/backups/info",
		"method":   "get",
	})
	if err != nil {
		return "", err
	}
	top, ok := result.(map[string]interface{})
	if !ok {
		return "", fmt.Errorf("unexpected reply from /backups/info")
	}
	backups, _ := top["backups"].([]interface{})
	for _, item := range backups {
		backup, _ := item.(map[string]interface{})
		if slug, _ := backup["slug"].(string); slug == backupID {
			backupType, _ := backup["type"].(string)
			return backupType, nil
		}
	}
	return "", nil
}

// annotateBackupScope adds the facts a reader needs to judge what a backup
// holds: how many add-ons and folders, and its type. Core's backup/details
// lists the add-ons and folders but carries no type; the Supervisor records one
// per backup (it is "full" only when everything was included). Without a
// Supervisor to ask, or for a backup it does not know, the type is "unknown".
func annotateBackupScope(backup map[string]interface{}, ws supervisorInventory) {
	addons, _ := backup["addons"].([]interface{})
	folders, _ := backup["folders"].([]interface{})
	backup["app_count"] = len(addons)
	backup["folder_count"] = len(folders)

	backupID, _ := backup["backup_id"].(string)
	backupType := "unknown"
	if backupID != "" {
		if stored, err := supervisorBackupType(ws, backupID); err == nil && stored != "" {
			backupType = stored
		}
	}
	backup["type"] = backupType
}
