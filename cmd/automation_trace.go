package cmd

import (
	"fmt"
	"slices"
	"strings"

	"github.com/home-assistant/hab/client"
	"github.com/home-assistant/hab/output"
	"github.com/spf13/cobra"
)

var (
	automationTraceRunID string
	automationTraceID    string
)

var automationTraceCmd = &cobra.Command{
	Use:     "trace [automation_id]",
	Short:   "Get execution traces for debugging",
	Long:    `Get execution traces for an automation.`,
	GroupID: automationGroupCommands,
	Args:    cobra.MaximumNArgs(1),
	RunE:    runAutomationTrace,
}

func init() {
	automationCmd.AddCommand(automationTraceCmd)
	automationTraceCmd.Flags().StringVar(&automationTraceID, "automation", "", "Automation ID to get traces for")
	automationTraceCmd.Flags().StringVar(&automationTraceID, "automation-id", "", "Alias for --automation")
	automationTraceCmd.Flags().StringVar(&automationTraceRunID, "run-id", "", "Specific run ID to get trace for")
}

func runAutomationTrace(cmd *cobra.Command, args []string) error {
	automationID, err := resolveArg(automationTraceID, args, 0, "automation ID")
	if err != nil {
		return err
	}
	automationID = ensureDomainPrefix(automationID, "automation")

	textMode := getTextMode()

	ws, err := getWSClient()
	if err != nil {
		return err
	}
	defer ws.Close()

	rest, err := getRESTClient()
	if err != nil {
		return err
	}
	itemID, err := resolveAutomationConfigID(rest, automationID)
	if err != nil {
		return err
	}

	var result interface{}
	if automationTraceRunID != "" {
		result, err = ws.SendCommand("trace/get", map[string]interface{}{
			"domain":  "automation",
			"item_id": itemID,
			"run_id":  automationTraceRunID,
		})
	} else {
		result, err = ws.SendCommand("trace/list", map[string]interface{}{
			"domain":  "automation",
			"item_id": itemID,
		})
	}
	if err != nil {
		return err
	}

	if automationTraceRunID == "" {
		// An empty list reads as "never ran", but it is also what trace/list
		// answers for an ID that is not an automation at all.
		if isEmptyResult(result) {
			states, err := ws.GetStates()
			if err != nil {
				return err
			}
			if !hasAutomation(states, automationID, itemID) {
				return &client.APIError{
					Code:         client.ErrCodeNotFound,
					Message:      fmt.Sprintf("No automation %s: there is none, or it is disabled and has no state.", automationID),
					Category:     "not_found",
					LikelyCause:  "The ID is not an automation entity ID or ID on this instance.",
					SuggestedFix: "Run 'hab automation list' and use an entity ID or ID from it.",
				}
			}
		}
		result = annotateIDResult(result, "", "run_id")
	}
	output.PrintOutputWithContext(result, textMode, "", output.EnvelopeContext{Operation: "trace", ResourceType: "automation"})
	return nil
}

// hasAutomation reports whether an automation has the entity ID or the config ID.
func hasAutomation(states []interface{}, entityID, configID string) bool {
	return slices.ContainsFunc(states, func(item interface{}) bool {
		state, _ := item.(map[string]interface{})
		id, _ := state["entity_id"].(string)
		attributes, _ := state["attributes"].(map[string]interface{})
		return id == entityID || (strings.HasPrefix(id, "automation.") && attributes["id"] == configID)
	})
}

// isEmptyResult reports a reply that carries no items (null or an empty list).
func isEmptyResult(result interface{}) bool {
	switch value := result.(type) {
	case nil:
		return true
	case []interface{}:
		return len(value) == 0
	}
	return false
}
