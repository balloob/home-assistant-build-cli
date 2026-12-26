package cmd

import (
	"fmt"
	"strings"

	"github.com/home-assistant/hab/client"
	"github.com/home-assistant/hab/output"
	"github.com/spf13/cobra"
)

// HelperCategory represents the API pattern used by a helper type.
type HelperCategory int

const (
	// HelperCategoryWS uses WebSocket for list/create/delete.
	HelperCategoryWS HelperCategory = iota
	// HelperCategoryConfigFlow uses WS for list and REST config flow for create/delete.
	HelperCategoryConfigFlow
)

// HelperDef defines a helper type for factory registration.
type HelperDef struct {
	// TypeName is the HA internal type name (e.g., "input_boolean", "derivative").
	TypeName string
	// CommandName is the cobra command name (e.g., "input-boolean", "derivative").
	CommandName string
	// DisplayName is the human-readable name (e.g., "input boolean", "derivative sensor").
	DisplayName string

	// Short and Long descriptions for the parent command.
	Short string
	Long  string

	// Category selects the API pattern for list/delete.
	Category HelperCategory

	// TypeDescription is a short human-readable description of what this helper
	// type does. Used by the "helper types" command.
	TypeDescription string
	// CreateParams lists the parameter summaries shown by "helper types"
	// (e.g., "name (required)", "icon", "initial (true/false)").
	CreateParams []string

	// Create command (all optional — if RunCreate is nil, no create subcommand is registered).
	CreateShort   string
	CreateLong    string
	CreateExample string
	SetupFlags    func(cmd *cobra.Command)
	RunCreate     func(cmd *cobra.Command, args []string) error
	RequiredFlags []string // Flag names to mark as required

	// ExtraCommands registers further subcommands under the helper's parent
	// (a group's update command). It owns its flags and annotations.
	ExtraCommands func(parentCmd *cobra.Command)
}

// helperTypeRegistry collects every HelperDef registered via registerHelperType.
// The "helper types" command reads this to produce its output, so new helper
// types are automatically listed without maintaining a separate hardcoded list.
var helperTypeRegistry []HelperDef

// registerHelperType creates and registers parent, list, delete, and optionally create
// subcommands for a helper type under the helperCmd parent. It also records the
// definition in helperTypeRegistry for the "helper types" command.
func registerHelperType(def HelperDef) {
	helperTypeRegistry = append(helperTypeRegistry, def)
	parentCmd := &cobra.Command{
		Use:     def.CommandName,
		Short:   def.Short,
		Long:    def.Long,
		GroupID: helperGroupSubcommands,
	}
	mergeSchemaAnnotation(parentCmd, SchemaAnnotation{
		SideEffect:   "meta",
		OutputMode:   "json_envelope",
		Capabilities: []string{"auth", "ws", "rest"},
		ResourceType: def.TypeName,
	})
	helperCmd.AddCommand(parentCmd)

	// List subcommand
	registerHelperList(parentCmd, def)

	// Delete subcommand
	registerHelperDelete(parentCmd, def)

	// Create subcommand (optional)
	if def.RunCreate != nil {
		var plan bool
		var dryRun bool
		createCmd := &cobra.Command{
			Use:     "create <name>",
			Short:   def.CreateShort,
			Long:    def.CreateLong,
			Example: def.CreateExample,
			Args:    cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				if planRequested(plan, dryRun) {
					steps := []string{"Validate create flags and payload."}
					if def.Category == HelperCategoryWS {
						steps = append(steps,
							"Connect to Home Assistant WebSocket API.",
							fmt.Sprintf("Send %s/create command with helper configuration.", def.TypeName),
						)
					} else {
						steps = append(steps,
							fmt.Sprintf("Start %s config flow.", def.TypeName),
							"Submit form data and finalize config entry creation.",
						)
					}

					printMutationPlan(MutationPlan{
						WouldChange: true,
						Target: map[string]any{
							"resource": def.TypeName,
							"name":     args[0],
						},
						Steps: steps,
						VerificationCommands: []string{
							fmt.Sprintf("hab helper %s list --json", def.CommandName),
						},
						RequiresConfirmation: false,
					}, getTextMode(), def.TypeName)
					return nil
				}
				return def.RunCreate(cmd, args)
			},
		}
		mergeSchemaAnnotation(createCmd, SchemaAnnotation{
			SideEffect:   "write",
			OutputMode:   "json_envelope",
			Capabilities: helperCreateCapabilities(def),
			ResourceType: def.TypeName,
			InputSources: []string{"args", "flags"},
		})
		if def.SetupFlags != nil {
			def.SetupFlags(createCmd)
		}
		for _, flag := range def.RequiredFlags {
			createCmd.MarkFlagRequired(flag)
		}
		registerMutationPlanFlags(createCmd, &plan, &dryRun)
		parentCmd.AddCommand(createCmd)
	}

	if def.ExtraCommands != nil {
		def.ExtraCommands(parentCmd)
	}
}

// registerHelperList creates the "list" subcommand for a helper type.
func registerHelperList(parentCmd *cobra.Command, def HelperDef) {
	var lf *ListFlags

	listCmd := &cobra.Command{
		Use:   "list",
		Short: fmt.Sprintf("List all %s helpers", def.DisplayName),
		Long:  fmt.Sprintf("List all %s helpers.", def.DisplayName),
		RunE: func(cmd *cobra.Command, args []string) error {
			textMode := getTextMode()

			ws, err := getWSClient()
			if err != nil {
				return err
			}
			defer ws.Close()

			if def.Category == HelperCategoryWS {
				return runWSList(ws, def, textMode, lf)
			}
			return runConfigFlowList(ws, def, textMode, lf)
		},
	}
	mergeSchemaAnnotation(listCmd, SchemaAnnotation{
		SideEffect:   "read",
		OutputMode:   "json_envelope",
		Capabilities: helperListCapabilities(def),
		ResourceType: def.TypeName,
		InputSources: []string{"flags"},
	})

	lf = RegisterListFlags(listCmd, "id")
	parentCmd.AddCommand(listCmd)
}

// runWSList handles the list command for WS-based helpers.
func runWSList(ws client.WebSocketAPI, def HelperDef, textMode bool, lf *ListFlags) error {
	helpers, err := ws.HelperList(def.TypeName)
	if err != nil {
		return err
	}

	helpers = annotateIDs(helpers, "id")
	if lf.RenderCount(len(helpers), textMode) {
		return nil
	}

	helpers = lf.ApplyLimit(helpers)

	if lf.RenderBrief(helpers, textMode, "id", "name") {
		return nil
	}

	output.PrintOutputWithContext(helpers, textMode, "", output.EnvelopeContext{
		Operation:    "list",
		ResourceType: def.TypeName,
	})
	return nil
}

// runConfigFlowList handles the list command for config-flow-based helpers.
func runConfigFlowList(ws client.WebSocketAPI, def HelperDef, textMode bool, lf *ListFlags) error {
	entries, err := ws.ConfigEntriesList("")
	if err != nil {
		return err
	}

	entries = filterConfigEntries(annotateIDs(entries, "entry_id"), def.TypeName)
	result := make([]map[string]interface{}, 0, len(entries))
	for _, e := range entries {
		entry, ok := e.(map[string]interface{})
		if !ok {
			continue
		}
		item := map[string]interface{}{
			"entry_id": entry["entry_id"],
			"short_id": entry["short_id"],
			"title":    entry["title"],
		}
		if domain, ok := entry["domain"].(string); ok {
			item["domain"] = domain
		}
		result = append(result, item)
	}

	if lf.RenderCount(len(result), textMode) {
		return nil
	}

	result = lf.ApplyLimitMap(result)

	if lf.RenderBriefMap(result, textMode, "entry_id", "title") {
		return nil
	}

	output.PrintOutputWithContext(result, textMode, "", output.EnvelopeContext{
		Operation:    "list",
		ResourceType: def.TypeName,
	})
	return nil
}

// registerHelperDelete creates the "delete" subcommand for a helper type.
func registerHelperDelete(parentCmd *cobra.Command, def HelperDef) {
	var plan bool
	var dryRun bool
	deleteCmd := &cobra.Command{
		Use:   "delete <id>",
		Short: fmt.Sprintf("Delete a %s helper", def.DisplayName),
		Long:  fmt.Sprintf("Delete a %s helper by entity ID or ID.", def.DisplayName),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			textMode := getTextMode()

			if planRequested(plan, dryRun) {
				steps := []string{}
				if def.Category == HelperCategoryWS {
					steps = []string{
						"Connect to Home Assistant WebSocket API.",
						fmt.Sprintf("Delete %s helper by entity/helper ID.", def.TypeName),
					}
				} else {
					steps = []string{
						"Resolve entity ID to config entry ID when needed.",
						"Delete config entry for the helper.",
					}
				}

				printMutationPlan(MutationPlan{
					WouldChange: true,
					Target: map[string]any{
						"resource": def.TypeName,
						"id":       id,
					},
					Steps: steps,
					Risks: []string{
						"This operation permanently removes the helper.",
					},
					RequiresConfirmation: false,
					VerificationCommands: []string{
						fmt.Sprintf("hab helper %s list --json", def.CommandName),
					},
				}, textMode, def.TypeName)
				return nil
			}

			if def.Category == HelperCategoryWS {
				return runWSDelete(id, def, textMode)
			}
			return runConfigFlowDelete(id, def, textMode)
		},
	}
	mergeSchemaAnnotation(deleteCmd, SchemaAnnotation{
		SideEffect:   "destructive",
		OutputMode:   "json_envelope",
		Capabilities: helperDeleteCapabilities(def),
		ResourceType: def.TypeName,
		InputSources: []string{"args"},
	})
	if deleteCmd.Annotations == nil {
		deleteCmd.Annotations = map[string]string{}
	}
	kind := "config_entry"
	if def.Category == HelperCategoryWS {
		kind = "helper:" + def.TypeName
	}
	deleteCmd.Annotations["hab.short_id_kind"] = kind
	registerMutationPlanFlags(deleteCmd, &plan, &dryRun)
	parentCmd.AddCommand(deleteCmd)
}

func helperListCapabilities(def HelperDef) []string {
	if def.Category == HelperCategoryConfigFlow {
		return []string{"auth", "ws"}
	}
	return []string{"auth", "ws"}
}

func helperDeleteCapabilities(def HelperDef) []string {
	if def.Category == HelperCategoryConfigFlow {
		return []string{"auth", "rest", "ws"}
	}
	return []string{"auth", "ws"}
}

func helperCreateCapabilities(def HelperDef) []string {
	if def.Category == HelperCategoryConfigFlow {
		return []string{"auth", "rest"}
	}
	return []string{"auth", "ws"}
}

// runWSDelete handles the delete command for WS-based helpers.
func runWSDelete(id string, def HelperDef, textMode bool) error {
	ws, err := getWSClient()
	if err != nil {
		return err
	}
	defer ws.Close()

	if err := deleteHelperByEntityOrEntryID(ws, id, def.TypeName); err != nil {
		return fmt.Errorf("failed to delete %s: %w", def.DisplayName, err)
	}

	result := map[string]interface{}{
		"id":      id,
		"deleted": true,
	}
	output.PrintSuccessWithContext(result, textMode, fmt.Sprintf("%s '%s' deleted successfully.", capitalize(def.DisplayName), id), output.EnvelopeContext{
		Operation:    "delete",
		ResourceType: def.TypeName,
	})
	return nil
}

// runConfigFlowDelete handles the delete command for config-flow-based helpers.
func runConfigFlowDelete(id string, def HelperDef, textMode bool) error {
	rest, err := getRESTClient()
	if err != nil {
		return err
	}

	entryID := id
	if strings.Contains(id, ".") {
		// Entity ID — resolve to config entry ID via WebSocket
		ws, err := getWSClient()
		if err != nil {
			return err
		}
		defer ws.Close()

		resolved, err := ws.ResolveEntityToConfigEntry(id)
		if err != nil {
			return fmt.Errorf("failed to resolve entity_id: %w", err)
		}
		if resolved == "" {
			return fmt.Errorf("entity %s does not have a config entry", id)
		}
		entryID = resolved
	}

	if err := rest.ConfigEntryDelete(entryID); err != nil {
		return fmt.Errorf("failed to delete %s: %w", def.DisplayName, err)
	}

	result := map[string]interface{}{
		"id":      id,
		"deleted": true,
	}
	output.PrintSuccessWithContext(result, textMode, fmt.Sprintf("%s '%s' deleted successfully.", capitalize(def.DisplayName), id), output.EnvelopeContext{
		Operation:    "delete",
		ResourceType: def.TypeName,
	})
	return nil
}

// helperWSCreate returns a RunE function for simple WS-based helper create commands.
// The buildParams callback builds the WS params map from command flags.
func helperWSCreate(typeName, displayName string, buildParams func(cmd *cobra.Command, name string) (map[string]interface{}, error)) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		name := args[0]
		textMode := getTextMode()

		ws, err := getWSClient()
		if err != nil {
			return err
		}
		defer ws.Close()

		params, err := buildParams(cmd, name)
		if err != nil {
			return err
		}

		result, err := ws.HelperCreate(typeName, params)
		if err != nil {
			return err
		}

		output.PrintSuccessWithContext(result, textMode, fmt.Sprintf("%s '%s' created successfully.", capitalize(displayName), name), output.EnvelopeContext{
			Operation:    "create",
			ResourceType: typeName,
		})
		return nil
	}
}

// configFlowStart initiates a config flow for the given integration and returns
// the flow_id. This is the common first step shared by all config-flow helpers.
func configFlowStart(rest client.RestAPI, typeName string) (string, error) {
	flowResult, err := rest.ConfigFlowCreate(typeName)
	if err != nil {
		return "", fmt.Errorf("failed to start config flow: %w", err)
	}
	flowID, ok := flowResult["flow_id"].(string)
	if !ok {
		return "", fmt.Errorf("no flow_id in response")
	}
	return flowID, nil
}

// configFlowCheckAbort returns an error if the step result indicates an abort.
// Returns nil if the result is not an abort.
func configFlowCheckAbort(result map[string]interface{}) error {
	if t, _ := result["type"].(string); t == "abort" {
		reason, _ := result["reason"].(string)
		return fmt.Errorf("config flow aborted: %s", reason)
	}
	return nil
}

// configFlowCheckFinal validates the final step of a config flow. It returns
// a result map containing the title and entry_id on success, or an error if
// the flow was aborted, returned an unexpected form, or had an unrecognised
// result type.
func configFlowCheckFinal(result map[string]interface{}) (map[string]interface{}, error) {
	resultType, _ := result["type"].(string)
	if resultType == "abort" {
		reason, _ := result["reason"].(string)
		return nil, fmt.Errorf("config flow aborted: %s", reason)
	}
	if resultType == "form" {
		if errors, ok := result["errors"].(map[string]interface{}); ok && len(errors) > 0 {
			return nil, fmt.Errorf("validation error: %v", errors)
		}
		return nil, fmt.Errorf("unexpected form step required: %v", result)
	}
	if resultType != "create_entry" {
		return nil, fmt.Errorf("unexpected flow result type: %s", resultType)
	}

	out := map[string]interface{}{
		"title": result["title"],
	}
	if entryResult, ok := result["result"].(map[string]interface{}); ok {
		if entryID, ok := entryResult["entry_id"]; ok {
			out["entry_id"] = entryID
		}
	}
	return out, nil
}

// helperConfigFlowCreate returns a RunE function for simple single-step config flow
// helper create commands. The buildFormData callback builds the form data map.
func helperConfigFlowCreate(typeName, displayName string, buildFormData func(cmd *cobra.Command, name string) (map[string]interface{}, error)) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		name := args[0]
		textMode := getTextMode()

		rest, err := getRESTClient()
		if err != nil {
			return err
		}

		flowID, err := configFlowStart(rest, typeName)
		if err != nil {
			return err
		}

		formData, err := buildFormData(cmd, name)
		if err != nil {
			return err
		}

		finalResult, err := rest.ConfigFlowStep(flowID, formData)
		if err != nil {
			return fmt.Errorf("failed to create %s: %w", displayName, err)
		}

		result, err := configFlowCheckFinal(finalResult)
		if err != nil {
			return err
		}

		output.PrintSuccessWithContext(result, textMode, fmt.Sprintf("%s '%s' created successfully.", capitalize(displayName), name), output.EnvelopeContext{
			Operation:    "create",
			ResourceType: typeName,
		})
		return nil
	}
}

// validTimeUnits is the set of accepted time-unit abbreviations for derivative
// and integration helpers.
var validTimeUnits = map[string]bool{"s": true, "min": true, "h": true, "d": true}

// validMetricPrefixes is the set of accepted SI metric prefixes.
var validMetricPrefixes = map[string]bool{
	"n": true, "µ": true, "m": true, "k": true,
	"M": true, "G": true, "T": true, "P": true,
}

// validateOneOf checks that value is a key in the allowed map.
// If value is empty and allowEmpty is true, validation passes.
// Returns nil on success or a formatted error naming the invalid value and
// listing the valid choices.
func validateOneOf(value, label string, allowed map[string]bool, allowEmpty bool) error {
	if value == "" && allowEmpty {
		return nil
	}
	if !allowed[value] {
		keys := make([]string, 0, len(allowed))
		for k := range allowed {
			keys = append(keys, k)
		}
		return fmt.Errorf("invalid %s: %s. Valid values: %s", label, value, strings.Join(keys, ", "))
	}
	return nil
}

// parseDuration converts HH:MM:SS format to a duration map for config flows.
func parseDuration(s string) map[string]interface{} {
	hours, minutes, seconds := 0, 0, 0
	fmt.Sscanf(s, "%d:%d:%d", &hours, &minutes, &seconds)
	return map[string]interface{}{
		"hours":   hours,
		"minutes": minutes,
		"seconds": seconds,
	}
}

// capitalize returns the string with the first letter uppercased.
func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
