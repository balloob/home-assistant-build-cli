package cmd

import (
	"fmt"
	"strings"

	"github.com/home-assistant/hab/output"
	"github.com/spf13/cobra"
)

var helperDeleteCmd = &cobra.Command{
	Use:   "delete <entity_id>",
	Short: "Delete any helper by entity ID",
	Long: `Delete any helper by its entity ID.

The entity's domain selects the path. Storage helpers (input_boolean, input_number,
input_text, input_select, input_datetime, input_button, counter, timer, schedule)
are deleted over the WebSocket API. Every other helper is a config entry, whatever
its entity domain: group, template, threshold, derivative, min_max, statistics,
utility_meter, switch_as_x, thermostat, ... The entity is resolved to its config
entry, the entry's integration is checked to be a helper, and that entry is
deleted. An entity that belongs to another integration is refused with the
integration named, so a light on a Zigbee device cannot be deleted as a light group.`,
	Example: `  hab helper delete input_boolean.my_toggle
  hab helper delete counter.page_views
  hab helper delete light.living_room_group
  hab helper delete climate.hall_thermostat --plan`,
	GroupID: helperGroupCommands,
	Args:    cobra.ExactArgs(1),
	RunE:    runHelperDelete,
}

var (
	helperDeleteForce  bool
	helperDeletePlan   bool
	helperDeleteDryRun bool
)

func init() {
	helperCmd.AddCommand(helperDeleteCmd)
	helperDeleteCmd.Flags().BoolVarP(&helperDeleteForce, "force", "f", false, "Skip confirmation")
	registerMutationPlanFlags(helperDeleteCmd, &helperDeletePlan, &helperDeleteDryRun)
	mergeSchemaAnnotation(helperDeleteCmd, SchemaAnnotation{
		SideEffect:   "destructive",
		OutputMode:   "json_envelope",
		Capabilities: []string{"auth", "rest", "ws"},
		ResourceType: "helper",
		InputSources: []string{"args", "flags"},
	})
}

// helperDeleteTarget is what a helper delete will remove.
type helperDeleteTarget struct {
	entityID string
	// helperType is the storage helper type, or the config entry's integration.
	helperType string
	// entry is set for config-entry helpers.
	entry map[string]interface{}
}

// resolveHelperDeleteTarget decides how a helper will be deleted. Storage
// helpers need no connection; config-entry helpers are resolved first so a
// plan can name the entry, and so nothing is deleted on a misresolved entity.
func resolveHelperDeleteTarget(entityID string) (helperDeleteTarget, error) {
	domain, _, ok := strings.Cut(entityID, ".")
	if !ok || domain == "" {
		return helperDeleteTarget{}, fmt.Errorf("invalid entity_id format: %s (expected domain.object_id)", entityID)
	}
	if helperDomains[domain] {
		return helperDeleteTarget{entityID: entityID, helperType: domain}, nil
	}
	ws, err := getWSClient()
	if err != nil {
		return helperDeleteTarget{}, err
	}
	defer func() {
		if err := ws.Close(); err != nil {
			noteWarning("Helper connection close failed.")
		}
	}()
	entry, err := resolveHelperConfigEntry(ws, entityID, "")
	if err != nil {
		return helperDeleteTarget{}, err
	}
	helperType, _ := entry["domain"].(string)
	return helperDeleteTarget{entityID: entityID, helperType: helperType, entry: entry}, nil
}

func runHelperDelete(cmd *cobra.Command, args []string) error {
	entityID := args[0]
	textMode := getTextMode()

	target, err := resolveHelperDeleteTarget(entityID)
	if err != nil {
		return err
	}

	targetFields := map[string]any{
		"resource":  "helper",
		"entity_id": entityID,
		"type":      target.helperType,
	}
	steps := []string{"Connect to Home Assistant WebSocket API."}
	if target.entry != nil {
		targetFields["config_entry_id"] = target.entry["entry_id"]
		if title, ok := target.entry["title"].(string); ok && title != "" {
			targetFields["title"] = title
		}
		steps = append(steps, "Resolve the entity to its config entry and confirm the entry's integration is a helper.",
			"Delete the config entry; the helper's entity goes with it.")
	} else {
		steps = append(steps, fmt.Sprintf("Send the %s/delete command for the helper.", target.helperType))
	}
	risks := []string{"This operation permanently removes the helper entity/configuration."}
	if target.entry != nil {
		risks = append(risks, "References in automations, scripts and dashboards are not rewritten.")
	}

	if planRequested(helperDeletePlan, helperDeleteDryRun) {
		printMutationPlan(MutationPlan{
			WouldChange:          true,
			Target:               targetFields,
			Steps:                steps,
			Risks:                risks,
			RequiresConfirmation: !helperDeleteForce,
			VerificationCommands: []string{"hab helper list --json"},
		}, textMode, "helper")
		return nil
	}

	if err := confirmAction(helperDeleteForce, fmt.Sprintf("Delete helper %s?", entityID), "delete helper"); err != nil {
		return err
	}

	ws, err := getWSClient()
	if err != nil {
		return err
	}
	defer ws.Close()

	if target.entry != nil {
		err = deleteHelperByEntityOrEntryID(ws, target.entry["entry_id"].(string), target.helperType)
	} else {
		err = deleteHelperByEntityOrEntryID(ws, entityID, target.helperType)
	}
	if err != nil {
		return fmt.Errorf("failed to delete helper: %w", err)
	}

	result := map[string]interface{}{
		"entity_id": entityID,
		"type":      target.helperType,
		"deleted":   true,
	}
	if target.entry != nil {
		result["config_entry_id"] = target.entry["entry_id"]
	}

	output.PrintSuccessWithContext(result, textMode, fmt.Sprintf("Helper '%s' deleted successfully.", entityID), output.EnvelopeContext{Operation: "delete", ResourceType: "helper"})
	return nil
}
