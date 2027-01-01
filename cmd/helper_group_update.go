package cmd

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/home-assistant/hab/client"
	"github.com/home-assistant/hab/output"
	"github.com/spf13/cobra"
)

// groupUpdateOptions is the parsed form of the member flags.
type groupUpdateOptions struct {
	members, add, remove []string
}

var helperGroupUpdate = groupUpdateOptions{}
var (
	helperGroupUpdatePlan   bool
	helperGroupUpdateDryRun bool
)

// registerHelperGroupUpdate adds "hab helper group update", which edits a
// group's member list through the group integration's options flow so the
// entity ID and config entry survive (delete + recreate mints a new entry and
// can renumber the entity, breaking every reference to it).
func registerHelperGroupUpdate(parentCmd *cobra.Command) {
	updateCmd := &cobra.Command{
		Use:   "update <entity_id>",
		Short: "Change the members of a group helper",
		Long: `Change the member list of a group helper without recreating it.

The group keeps its entity ID and config entry, so automations, scripts and
dashboards that reference it keep working. --members replaces the list; --add
and --remove change it. Every other option of the group (hide members, all
members must be on, sensor aggregation) keeps its current value.

Use --plan to see the member list before and after without writing.
The result reports saved (the options flow completed) and verified (the group's
entity_id attribute read back with the requested members) separately.`,
		Example: `  hab helper group update light.living_room_lights --remove light.lamp --plan
  hab helper group update light.living_room_lights --members light.a,light.b,light.c
  hab helper group update binary_sensor.hall_motion --add binary_sensor.hall_motion_2 --json`,
		Args: cobra.ExactArgs(1),
		RunE: runHelperGroupUpdateCmd,
	}
	updateCmd.Flags().StringSliceVar(&helperGroupUpdate.members, "members", nil, "The complete new member list (replaces the current one)")
	updateCmd.Flags().StringSliceVar(&helperGroupUpdate.add, "add", nil, "Members to add, keeping the current ones")
	updateCmd.Flags().StringSliceVar(&helperGroupUpdate.remove, "remove", nil, "Members to take out")
	registerMutationPlanFlags(updateCmd, &helperGroupUpdatePlan, &helperGroupUpdateDryRun)
	mergeSchemaAnnotation(updateCmd, SchemaAnnotation{
		SideEffect:   "write",
		OutputMode:   "json_envelope",
		Capabilities: []string{"auth", "rest", "ws"},
		ResourceType: "group",
		InputSources: []string{"args", "flags"},
		FlagConstraints: []SchemaFlagConstraint{
			{Type: "at_least_one", Flags: []string{"members", "add", "remove"}, Description: "Provide the new list or a change to it. --members replaces the list and cannot be combined with --add or --remove."},
		},
	})
	parentCmd.AddCommand(updateCmd)
}

// nextGroupMembers applies the member flags to the current list. It returns
// the new list and, for the report, what was added and what was removed.
func nextGroupMembers(current []string, opts groupUpdateOptions) (next, added, removed []string, err error) {
	switch {
	case len(opts.members) > 0 && (len(opts.add) > 0 || len(opts.remove) > 0):
		return nil, nil, nil, fmt.Errorf("--members replaces the list; do not combine it with --add or --remove")
	case len(opts.members) == 0 && len(opts.add) == 0 && len(opts.remove) == 0:
		return nil, nil, nil, fmt.Errorf("provide --members, --add or --remove")
	}

	next = slices.Clone(current)
	if len(opts.members) > 0 {
		next = nil
	}
	for _, member := range append(slices.Clone(opts.members), opts.add...) {
		if !slices.Contains(next, member) {
			next = append(next, member)
		}
	}
	for _, member := range opts.remove {
		if !slices.Contains(next, member) {
			return nil, nil, nil, fmt.Errorf("%s is not a member of the group", member)
		}
		next = slices.DeleteFunc(next, func(m string) bool { return m == member })
	}
	for _, member := range next {
		domain, objectID, _ := strings.Cut(member, ".")
		if domain == "" || objectID == "" || strings.Contains(objectID, ".") {
			return nil, nil, nil, fmt.Errorf("%q is not an entity ID (expected domain.object_id)", member)
		}
	}
	// Nothing added or removed is an empty list in the report, not null.
	added, removed = []string{}, []string{}
	for _, member := range next {
		if !slices.Contains(current, member) {
			added = append(added, member)
		}
	}
	for _, member := range current {
		if !slices.Contains(next, member) {
			removed = append(removed, member)
		}
	}
	return next, added, removed, nil
}

// groupOptionsPayload builds the submit for one options-flow step: the new
// members for the entities field, and the current value of every other field,
// which the form carries as a suggested value or a default. A required field
// with neither cannot be kept, so the step is refused instead of guessed.
func groupOptionsPayload(schema any, members []string, setMembers bool) (map[string]any, error) {
	fields, _ := schema.([]any)
	payload := map[string]any{}
	for _, item := range fields {
		field, _ := item.(map[string]any)
		name, _ := field["name"].(string)
		if name == "" {
			continue
		}
		if name == "entities" && setMembers {
			payload[name] = members
			continue
		}
		if description, ok := field["description"].(map[string]any); ok {
			if value, ok := description["suggested_value"]; ok && value != nil {
				payload[name] = value
				continue
			}
		}
		if value, ok := field["default"]; ok && value != nil {
			payload[name] = value
			continue
		}
		if required, _ := field["required"].(bool); required {
			return nil, fmt.Errorf("cannot keep the current value of the options field %q; use 'hab integration options' with an explicit --data payload", name)
		}
	}
	if setMembers {
		if _, ok := payload["entities"]; !ok {
			return nil, fmt.Errorf("the options form has no entities field; use 'hab integration options' to step through it")
		}
	}
	if len(payload) == 0 {
		return nil, fmt.Errorf("the options form has no fields to submit")
	}
	return payload, nil
}

// groupStateMembers reads a group's current member list from its state. ok is
// false when the state has no list: an unavailable group does not report one.
func groupStateMembers(rest client.RestAPI, entityID string) (members []string, ok bool, err error) {
	state, err := rest.GetState(entityID)
	if err != nil {
		return nil, false, fmt.Errorf("failed to read %s; a disabled group cannot be updated: %w", entityID, err)
	}
	attributes, _ := state["attributes"].(map[string]any)
	raw, ok := attributes["entity_id"].([]any)
	return stringItems(raw), ok, nil
}

// groupOptionMembers reads the saved member list from the group's options form
// and abandons the flow, so nothing changes.
func groupOptionMembers(rest client.RestAPI, entryID string) ([]string, error) {
	step, err := rest.ConfigEntryOptionsFlowStart(entryID)
	if err != nil {
		return nil, fmt.Errorf("failed to read the group's options: %w", err)
	}
	if flowID, _ := step["flow_id"].(string); flowID != "" {
		if err := rest.ConfigEntryOptionsFlowAbort(flowID); err != nil {
			noteWarning("The options flow that read the group's members was not closed.")
		}
	}
	fields, _ := step["data_schema"].([]any)
	for _, item := range fields {
		field, _ := item.(map[string]any)
		if field["name"] != "entities" {
			continue
		}
		description, _ := field["description"].(map[string]any)
		if raw, ok := description["suggested_value"].([]any); ok {
			return stringItems(raw), nil
		}
	}
	return nil, fmt.Errorf("the group's options do not list its members")
}

func stringItems(raw []any) []string {
	items := make([]string, 0, len(raw))
	for _, item := range raw {
		if text, ok := item.(string); ok {
			items = append(items, text)
		}
	}
	return items
}

// prepareHelperGroupUpdate does the reads a plan and an update both need: the
// group's config entry, its current members and the resulting member list.
func prepareHelperGroupUpdate(entityID string, opts groupUpdateOptions) (entry map[string]interface{}, current, next, added, removed []string, err error) {
	ws, err := getWSClient()
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	defer func() {
		if err := ws.Close(); err != nil {
			noteWarning("Group connection close failed.")
		}
	}()
	entry, err = resolveHelperConfigEntry(ws, entityID, "group")
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	rest, err := getRESTClient()
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	current, ok, err := groupStateMembers(rest, entityID)
	if err == nil && !ok {
		current, err = groupOptionMembers(rest, entry["entry_id"].(string))
	}
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	next, added, removed, err = nextGroupMembers(current, opts)
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	return entry, current, next, added, removed, nil
}

// applyHelperGroupUpdate runs the options flow: start it, submit the member
// form keeping every other option as it is, and stop at the created entry.
// An unfinished flow is aborted so none is left pending.
func applyHelperGroupUpdate(rest client.RestAPI, entryID string, next []string) error {
	abort := func(flowID string) {
		if flowID != "" {
			_ = rest.ConfigEntryOptionsFlowAbort(flowID)
		}
	}
	step, err := rest.ConfigEntryOptionsFlowStart(entryID)
	if err != nil {
		return fmt.Errorf("failed to start the options flow: %w", err)
	}
	for attempt := 0; attempt < 5; attempt++ {
		flowID, _ := step["flow_id"].(string)
		switch stepType, _ := step["type"].(string); stepType {
		case "create_entry":
			return nil
		case "abort":
			reason, _ := step["reason"].(string)
			return fmt.Errorf("options flow aborted: %s", reason)
		case "form":
			if formErrors, ok := step["errors"].(map[string]any); ok && len(formErrors) > 0 {
				abort(flowID)
				return fmt.Errorf("Home Assistant rejected the options: %v", formErrors)
			}
			payload, err := groupOptionsPayload(step["data_schema"], next, attempt == 0)
			if err != nil {
				abort(flowID)
				return err
			}
			step, err = rest.ConfigEntryOptionsFlowStep(flowID, payload)
			if err != nil {
				abort(flowID)
				return fmt.Errorf("failed to submit the options form: %w", err)
			}
		default:
			abort(flowID)
			return fmt.Errorf("unexpected options flow step type %q", stepType)
		}
	}
	flowID, _ := step["flow_id"].(string)
	abort(flowID)
	return fmt.Errorf("the options flow did not finish in five steps")
}

// groupUpdateVerifyAttempts bounds how long waitGroupMembers polls the group's
// state before reporting the change as saved but unverified.
var groupUpdateVerifyAttempts = 10

// waitGroupMembers reads the group back until its state shows the requested
// members; the entry updates first and the entity follows.
func waitGroupMembers(rest client.RestAPI, entityID string, want []string) (observed []string, ok bool) {
	for attempt := 0; attempt < groupUpdateVerifyAttempts; attempt++ {
		if current, found, err := groupStateMembers(rest, entityID); err == nil && found {
			observed = current
			if slices.Equal(current, want) {
				return current, true
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	return observed, false
}

func runHelperGroupUpdateCmd(cmd *cobra.Command, args []string) error {
	entityID := args[0]
	textMode := getTextMode()

	entry, current, next, added, removed, err := prepareHelperGroupUpdate(entityID, helperGroupUpdate)
	if err != nil {
		return err
	}
	entryID, _ := entry["entry_id"].(string)
	title, _ := entry["title"].(string)
	changed := !slices.Equal(current, next)

	if planRequested(helperGroupUpdatePlan, helperGroupUpdateDryRun) {
		printMutationPlan(MutationPlan{
			WouldChange:          changed,
			ChangeDetection:      "member_list_compared_with_state",
			Target:               map[string]any{"resource": "group", "entity_id": entityID, "config_entry_id": entryID, "title": title},
			Inputs:               map[string]any{"members_before": current, "members_after": next, "added": added, "removed": removed},
			Steps:                []string{"Start the group's options flow.", "Submit the member list; other options keep their current values.", "Read the group back and compare its members."},
			VerificationCommands: []string{"hab entity get " + entityID},
			RequiresConfirmation: false,
		}, textMode, "group")
		return nil
	}

	result := map[string]any{
		"entity_id":       entityID,
		"config_entry_id": entryID,
		"members_before":  current,
		"members_after":   next,
		"added":           added,
		"removed":         removed,
		"changed":         changed,
		"saved":           false,
	}
	if title != "" {
		result["title"] = title
	}
	message := fmt.Sprintf("Members of %s are unchanged; nothing to save.", entityID)
	if changed {
		rest, err := getRESTClient()
		if err != nil {
			return err
		}
		if err := applyHelperGroupUpdate(rest, entryID, next); err != nil {
			return &client.APIError{Code: "GROUP_UPDATE_FAILED", Message: err.Error(), Details: map[string]any{"result": result, "retryable": false}}
		}
		result["saved"] = true
		observed, ok := waitGroupMembers(rest, entityID, next)
		result["verified"] = ok
		if !ok {
			result["observed_members"] = observed
			noteWarning("The group's state does not yet show the new members; read it again before relying on the change.")
		}
		message = fmt.Sprintf("Members of %s updated (added %d, removed %d); %s", entityID, len(added), len(removed), map[bool]string{true: "read back and verified.", false: "saved but not yet visible."}[ok])
	}

	output.PrintOutputWithContext(result, textMode, message, output.EnvelopeContext{
		Operation:            "update",
		ResourceType:         "group",
		VerificationCommands: []string{"hab entity get " + entityID},
	})
	return nil
}
