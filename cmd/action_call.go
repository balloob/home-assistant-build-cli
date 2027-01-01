package cmd

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/home-assistant/hab/client"
	"github.com/home-assistant/hab/output"
	"github.com/spf13/cobra"
)

var (
	actionCallName           string
	actionCallData           string
	actionCallEntity         string
	actionCallArea           string
	actionCallReturnResponse bool
	actionCallTimeout        time.Duration
)

var actionCallCmd = &cobra.Command{
	Use:   "call [domain.action]",
	Short: "Call an action with data",
	Long: `Call a Home Assistant action (service) with optional data.

Home Assistant answers when the action is finished. Raise --timeout for a slow
one, such as conversation.process with a language model. An action that times
out may still complete in Home Assistant.`,
	Example: `  hab action call light.turn_on -e light.kitchen
  hab action call climate.set_temperature -e climate.living_room -d '{"temperature": 22}'
  hab action call weather.get_forecasts -e weather.home -d '{"type":"daily"}' -r
  hab action call light.turn_off -a living_room
  hab action call conversation.process -d '{"text":"Is a window open?"}' -r --timeout 2m`,
	Args: cobra.MaximumNArgs(1),
	RunE: runActionCall,
}

func init() {
	actionCmd.AddCommand(actionCallCmd)
	actionCallCmd.Flags().StringVar(&actionCallName, "action", "", "Action name in domain.action format")
	actionCallCmd.Flags().StringVar(&actionCallName, "action-name", "", "Alias for --action")
	actionCallCmd.Flags().StringVarP(&actionCallData, "data", "d", "", "Action data as JSON")
	actionCallCmd.Flags().StringVarP(&actionCallEntity, "entity", "e", "", "Target entity ID")
	actionCallCmd.Flags().StringVar(&actionCallEntity, "entity-id", "", "Alias for --entity")
	actionCallCmd.Flags().StringVarP(&actionCallArea, "area", "a", "", "Target area ID")
	actionCallCmd.Flags().StringVar(&actionCallArea, "area-id", "", "Alias for --area")
	actionCallCmd.Flags().BoolVarP(&actionCallReturnResponse, "return-response", "r", false, "Return action response")
	actionCallCmd.Flags().DurationVar(&actionCallTimeout, "timeout", client.DefaultTimeout, "Maximum time to wait for the action to finish")
	mergeSchemaAnnotation(actionCallCmd, SchemaAnnotation{
		SideEffect:   "write",
		OutputMode:   "json_envelope",
		Capabilities: []string{"auth", "rest"},
		ResourceType: "action",
		InputSources: []string{"args", "flags"},
	})
}

func runActionCall(cmd *cobra.Command, args []string) error {
	if actionCallTimeout <= 0 {
		return inputErrorf("--timeout must be positive")
	}
	actionName, err := resolveArg(actionCallName, args, 0, "action name")
	if err != nil {
		return err
	}
	textMode := getTextMode()

	// Parse action name
	parts := strings.SplitN(actionName, ".", 2)
	if len(parts) != 2 {
		return fmt.Errorf("invalid action format: %s. Expected domain.action", actionName)
	}
	domain := parts[0]
	service := parts[1]

	// Parse data
	serviceData := make(map[string]interface{})
	if actionCallData != "" {
		if err := json.Unmarshal([]byte(actionCallData), &serviceData); err != nil {
			return fmt.Errorf("invalid JSON data: %w", err)
		}
	}

	// Add target
	if actionCallEntity != "" {
		serviceData["entity_id"] = actionCallEntity
	}
	if actionCallArea != "" {
		serviceData["area_id"] = actionCallArea
	}

	if err := resolveIDReferences(serviceData); err != nil {
		return err
	}
	restClient, err := getRESTClient()
	if err != nil {
		return err
	}

	if concrete, ok := restClient.(*client.RestClient); ok {
		concrete.Timeout = actionCallTimeout
	}

	var result interface{}
	if actionCallReturnResponse {
		result, err = restClient.CallServiceWithResponse(domain, service, serviceData)
	} else {
		result, err = restClient.CallService(domain, service, serviceData)
	}
	if err != nil {
		return err
	}

	if actionCallReturnResponse && result != nil {
		output.PrintOutputWithContext(result, textMode, "", output.EnvelopeContext{Operation: "call", ResourceType: "action"})
	} else {
		output.PrintSuccessWithContext(nil, textMode, fmt.Sprintf("Action %s called successfully.", actionName), output.EnvelopeContext{Operation: "call", ResourceType: "action"})
	}

	return nil
}
