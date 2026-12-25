package cmd

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/home-assistant/hab/client"
	"github.com/home-assistant/hab/output"
	"github.com/spf13/cobra"
)

var actionListEntity string

var actionListCmd = &cobra.Command{
	Use:   "list [domain]",
	Short: "List available actions",
	Long: `List all available actions, optionally filtered by domain.

Use --entity to list only the actions that apply to one entity, as Home
Assistant 2025.12+ decides from its domain, integration, and supported
features.

Only actions that declare a target are listed. Those that declare none are
left out, such as homeassistant.update_entity, which takes the entity as a
data field, and a script's own script.<name>.

The list includes generic actions such as homeassistant.toggle. Giving a
domain as well keeps only that domain's actions, which also drops integration
actions such as frigate.ptz.

Home Assistant expands a group.* entity or a lock group into its members, so
it lists the actions of any of them. A disabled entity has no state and is
reported as not found.`,
	Example: `hab action list
hab action list light
hab action list --entity cover.garage_door
hab action list light --entity light.kitchen --json`,
	Args: cobra.MaximumNArgs(1),
	RunE: runActionList,
}

func init() {
	actionCmd.AddCommand(actionListCmd)
	actionListCmd.Flags().StringVarP(&actionListEntity, "entity", "e", "", "Only actions that apply to this entity")
	actionListCmd.Flags().StringVar(&actionListEntity, "entity-id", "", "Alias for --entity")
	mergeSchemaAnnotation(actionListCmd, SchemaAnnotation{
		SideEffect:   "read",
		OutputMode:   "json_envelope",
		Capabilities: []string{"auth", "rest", "ws"},
		ResourceType: "action",
		InputSources: []string{"args", "flags"},
	})
}

func runActionList(cmd *cobra.Command, args []string) error {
	var domain string
	if len(args) > 0 {
		domain = args[0]
	}

	// An unset shell variable must not turn the filter off.
	if actionListEntity == "" && (cmd.Flags().Changed("entity") || cmd.Flags().Changed("entity-id")) {
		return inputErrorf("--entity cannot be empty")
	}

	textMode := getTextMode()

	restClient, err := getRESTClient()
	if err != nil {
		return err
	}

	services, err := restClient.GetServices()
	if err != nil {
		return err
	}

	actions := collectActions(services, domain, nil)
	if actionListEntity != "" {
		applicable, err := entityActions(restClient, actionListEntity)
		if err != nil {
			return err
		}
		if len(applicable) == 0 {
			note := fmt.Sprintf("Home Assistant reports no actions for %s; it only lists entities that their integration has loaded.", actionListEntity)
			noteWarning(note)
			if textMode {
				fmt.Println(note)
			}
		}
		actions = slices.DeleteFunc(actions, func(action map[string]interface{}) bool {
			return !slices.Contains(applicable, action["action"])
		})
	}
	output.PrintOutputWithContext(actions, textMode, "", output.EnvelopeContext{Operation: "list", ResourceType: "action"})
	return nil
}

// entityActions returns the IDs of the actions that apply to the entity.
func entityActions(restClient client.RestAPI, entityID string) ([]interface{}, error) {
	// Home Assistant answers with an empty list for an entity that does not exist.
	if _, err := restClient.GetState(entityID); err != nil {
		return nil, err
	}
	ws, err := getWSClient()
	if err != nil {
		return nil, err
	}
	defer ws.Close()
	result, err := ws.SendCommand("get_services_for_target", map[string]interface{}{
		"target": map[string]interface{}{"entity_id": []string{entityID}},
	})
	if err != nil {
		return nil, err
	}
	ids, _ := result.([]interface{})
	return ids, nil
}

// collectActions iterates over service definitions, optionally filters by
// domain, and returns a slice of action maps.  If filter is non-nil, only
// actions for which filter returns true are included.
func collectActions(services []interface{}, domain string, filter func(actionInfo map[string]interface{}) bool) []map[string]interface{} {
	var actions []map[string]interface{}
	for _, s := range services {
		svc, ok := s.(map[string]interface{})
		if !ok {
			continue
		}

		svcDomain, _ := svc["domain"].(string)
		if domain != "" && svcDomain != domain {
			continue
		}

		svcServices, ok := svc["services"].(map[string]interface{})
		if !ok {
			continue
		}

		for actionName, actionData := range svcServices {
			actionInfo, _ := actionData.(map[string]interface{})

			if filter != nil && !filter(actionInfo) {
				continue
			}

			name, _ := actionInfo["name"].(string)
			if name == "" {
				name = actionName
			}
			description, _ := actionInfo["description"].(string)

			actions = append(actions, map[string]interface{}{
				"action":      svcDomain + "." + actionName,
				"name":        name,
				"description": description,
			})
		}
	}

	slices.SortFunc(actions, func(a, b map[string]interface{}) int {
		actionA, _ := a["action"].(string)
		actionB, _ := b["action"].(string)
		if cmpResult := cmp.Compare(actionA, actionB); cmpResult != 0 {
			return cmpResult
		}
		nameA, _ := a["name"].(string)
		nameB, _ := b["name"].(string)
		return cmp.Compare(nameA, nameB)
	})

	return actions
}
