package cmd

import (
	"fmt"
	"slices"
	"time"

	"github.com/home-assistant/hab/client"
	"github.com/home-assistant/hab/output"
	"github.com/spf13/cobra"
)

var (
	backupCreateAgents  []string
	backupCreateFull    bool
	backupCreateAddons  []string
	backupCreateFolders []string
	backupCreatePlan    bool
	backupCreateDryRun  bool
	// backupCreateTimeout bounds the wait for backup/generate. Current Home
	// Assistant versions answer at once with a job ID; older ones answered only
	// when the backup was finished.
	backupCreateTimeout time.Duration
)

// longBackupTimeout is the default wait for a backup or restore whose request
// runs to completion, as older Home Assistant versions did.
const longBackupTimeout = 30 * time.Minute

var backupCreateCmd = &cobra.Command{
	Use:   "create [name]",
	Short: "Create a new backup",
	Long: `Create a new Home Assistant backup.

By default the backup holds the Home Assistant configuration only, which Home
Assistant records as a partial backup. --full also includes every add-on and
every folder (the UI's full backup). --addons and --folders name specific
add-ons or folders to include next to the configuration instead; folders are
share, addons/local, ssl and media.

The backup is stored in the local backup agent unless --agent is given.
Current Home Assistant versions start the backup as a background job and answer
at once with a backup_job_id; 'hab backup list --json' shows the backup once it
is written. Older versions answered only when the backup was finished, so the
command waits up to --timeout (default 30m); a backup that outlives it is
reported as still running, not failed.
Run 'hab backup agents' to list the available agent IDs, and 'hab backup get' to
check what a backup holds.`,
	Example: `  hab backup create
  hab backup create "before upgrade" --full
  hab backup create "mosquitto only" --addons core_mosquitto
  hab backup create --folders ssl,share --json`,
	Args: cobra.MaximumNArgs(1),
	RunE: runBackupCreate,
}

func init() {
	backupCmd.AddCommand(backupCreateCmd)
	backupCreateCmd.Flags().StringSliceVar(&backupCreateAgents, "agent", nil, "Backup agent ID to store the backup in (repeatable, default: local agent)")
	backupCreateCmd.Flags().BoolVar(&backupCreateFull, "full", false, "Include every add-on and every folder, not only the Home Assistant configuration")
	backupCreateCmd.Flags().StringSliceVar(&backupCreateAddons, "addons", nil, "Add-on slugs to include next to the configuration (comma separated)")
	backupCreateCmd.Flags().StringSliceVar(&backupCreateFolders, "folders", nil, "Folders to include next to the configuration: share, addons/local, ssl, media")
	backupCreateCmd.Flags().DurationVar(&backupCreateTimeout, "timeout", longBackupTimeout, "Maximum time to wait for the backup to finish")
	registerMutationPlanFlags(backupCreateCmd, &backupCreatePlan, &backupCreateDryRun)
	mergeSchemaAnnotation(backupCreateCmd, SchemaAnnotation{
		SideEffect:   "write",
		OutputMode:   "json_envelope",
		Capabilities: []string{"auth", "ws"},
		ResourceType: "backup",
		InputSources: []string{"args", "flags"},
		FlagConstraints: []SchemaFlagConstraint{
			{Type: "mutually_exclusive", Flags: []string{"full", "addons"}, Description: "--full already includes every add-on."},
			{Type: "mutually_exclusive", Flags: []string{"full", "folders"}, Description: "--full already includes every folder."},
		},
	})
}

// allSupervisorFolders are the folders a Supervised installation can put in a
// backup, as Home Assistant core names them in backup/generate: the Supervisor's
// Folder enum (share, apps/local, ssl, media), with core accepting addons/local
// for the add-on folder.
var allSupervisorFolders = []string{"share", "addons/local", "ssl", "media"}

// backupGenerateParams is the backup/generate message for the flags. Without
// --full, --addons or --folders nothing about scope is sent, so Home Assistant
// keeps its default: the configuration only.
func backupGenerateParams(agents []string, name string, full bool, addons, folders []string) (map[string]interface{}, error) {
	if full && (len(addons) > 0 || len(folders) > 0) {
		return nil, fmt.Errorf("--full already includes every add-on and folder; do not combine it with --addons or --folders")
	}
	params := map[string]interface{}{"agent_ids": agents}
	if name != "" {
		params["name"] = name
	}
	switch {
	case full:
		params["include_all_addons"] = true
		params["include_homeassistant"] = true
		params["include_folders"] = slices.Clone(allSupervisorFolders)
	case len(addons) > 0 || len(folders) > 0:
		if len(addons) > 0 {
			params["include_addons"] = addons
		}
		if len(folders) > 0 {
			params["include_folders"] = folders
		}
		params["include_homeassistant"] = true
	}
	return params, nil
}

// backupScope describes what a backup/generate message will hold, for the plan
// and the result.
func backupScope(params map[string]interface{}) map[string]any {
	scope := map[string]any{"type": "partial", "homeassistant": true}
	addons, _ := params["include_addons"].([]string)
	scope["addons"] = addons
	if folders, ok := params["include_folders"].([]string); ok && len(folders) > 0 {
		scope["folders"] = folders
	} else {
		scope["folders"] = []string{}
	}
	if all, _ := params["include_all_addons"].(bool); all {
		scope["addons"] = "all"
		scope["type"] = "full"
	}
	return scope
}

func runBackupCreate(cmd *cobra.Command, args []string) error {
	textMode := getTextMode()

	ws, err := getWSClient()
	if err != nil {
		return err
	}
	defer ws.Close()
	if backupCreateTimeout <= 0 {
		return fmt.Errorf("--timeout must be positive")
	}
	setWSTimeout(ws, backupCreateTimeout)

	agentIDs := backupCreateAgents
	if len(agentIDs) == 0 {
		localID, err := findLocalBackupAgent(ws)
		if err != nil {
			return err
		}
		agentIDs = []string{localID}
	}

	name := ""
	if len(args) > 0 {
		name = args[0]
	}
	params, err := backupGenerateParams(agentIDs, name, backupCreateFull, backupCreateAddons, backupCreateFolders)
	if err != nil {
		return err
	}

	if planRequested(backupCreatePlan, backupCreateDryRun) {
		target := map[string]any{"resource": "backup"}
		if name != "" {
			target["name"] = name
		}
		for key, value := range backupScope(params) {
			target[key] = value
		}
		printMutationPlan(MutationPlan{
			WouldChange: true,
			Target:      target,
			Inputs:      map[string]any{"params": params},
			Steps: []string{
				"Connect to Home Assistant WebSocket API.",
				"Send backup generate command.",
				"Return backup metadata and status.",
			},
			VerificationCommands: []string{
				"hab backup list --json",
			},
			RequiresConfirmation: false,
		}, textMode, "backup")
		return nil
	}

	result, err := ws.BackupGenerate(params)
	if err != nil {
		return backupStillRunningError(err, "backup")
	}

	scope := backupScope(params)
	what := "Configuration backup"
	if backupCreateFull {
		what = "Full backup (configuration, all add-ons, all folders)"
	} else if len(backupCreateAddons) > 0 || len(backupCreateFolders) > 0 {
		what = fmt.Sprintf("Partial backup (%d add-ons, %d folders)", len(backupCreateAddons), len(backupCreateFolders))
	}
	if name != "" {
		what = fmt.Sprintf("'%s': %s", name, what)
	}
	// The reply is Home Assistant's backup metadata; the requested scope rides
	// along so a reader can compare the two with 'hab backup get'.
	result["requested"] = scope
	next := []string{"hab backup get <backup_id>"}
	message := fmt.Sprintf("%s created.", what)
	if jobID, ok := result["backup_job_id"].(string); ok && jobID != "" {
		// The backup is written in the background; the reply only names the job.
		message = fmt.Sprintf("%s is being written in the background (job %s).", what, jobID)
		next = []string{"hab backup list --json"}
	}
	output.PrintSuccessWithContext(result, textMode, message, output.EnvelopeContext{Operation: "create", ResourceType: "backup", NextSuggestedCommands: next})
	return nil
}

// setWSTimeout raises one command's wait for a request that runs long. The
// client is held through its interface, so the concrete type is asserted; a
// stand-in without the field keeps its own timing.
func setWSTimeout(ws client.WebSocketAPI, timeout time.Duration) {
	if concrete, ok := ws.(*client.WebSocketClient); ok {
		concrete.Timeout = timeout
	}
}

// backupStillRunningError turns a timed-out backup or restore into an
// unknown-outcome error: Home Assistant keeps working after the client gives
// up, so the resource must be inspected rather than the call retried.
func backupStillRunningError(err error, noun string) error {
	code, _, _ := classifyError(err)
	if code != client.ErrCodeTimeout {
		return err
	}
	return &client.APIError{
		Code:         code,
		Category:     "unknown_outcome",
		Message:      fmt.Sprintf("The %s did not finish within --timeout. Home Assistant may still be working on it; inspect before retrying.", noun),
		Details:      map[string]any{"retryable": false, "cause": "timeout"},
		SuggestedFix: "Wait, then check the result; raise --timeout for a larger instance.",
	}
}

// findLocalBackupAgent returns the ID of the agent that stores backups on the
// Home Assistant host. Core names it "backup.local"; on Supervisor installs it
// is "hassio.local".
func findLocalBackupAgent(ws interface {
	BackupAgentsInfo() (map[string]interface{}, error)
}) (string, error) {
	info, err := ws.BackupAgentsInfo()
	if err != nil {
		return "", err
	}
	agents, _ := info["agents"].([]interface{})
	found := ""
	for _, a := range agents {
		agent, _ := a.(map[string]interface{})
		id, _ := agent["agent_id"].(string)
		if id == "hassio.local" {
			return id, nil
		}
		if id == "backup.local" {
			found = id
		}
	}
	if found == "" {
		return "", fmt.Errorf("no local backup agent found; pass --agent (see 'hab backup agents')")
	}
	return found, nil
}
