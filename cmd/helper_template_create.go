package cmd

import (
	"fmt"
	"strings"

	"github.com/home-assistant/hab/output"
	"github.com/spf13/cobra"
)

// templateCreateOpts groups all flag values for the template create command.
type templateCreateOpts struct {
	// Type selector
	Type string
	// Common
	StateTemplate string
	// Sensor
	Unit        string
	DeviceClass string
	StateClass  string
	// Switch/Light/Fan
	TurnOn  string
	TurnOff string
	// Button
	Press string
	// Cover
	Open     string
	Close    string
	Stop     string
	Position string
	SetPos   string
	// Lock
	Lock   string
	Unlock string
	// Image
	URL string
	// Number
	Min      float64
	Max      float64
	Step     float64
	SetValue string
	// Select
	Options      []string
	SelectOption string
	// Weather
	Condition   string
	Temperature string
	Humidity    string
	// Light
	Brightness     string
	SetBrightness  string
	HS             string
	SetHS          string
	SetTemperature string
	// Fan
	Percentage string
	SetPct     string
	// Vacuum
	Start        string
	Pause        string
	ReturnToBase string
	Clean        string
	Locate       string
	SetFanSpeed  string
	FanSpeed     string
	FanSpeeds    []string
}

// package-level instance populated by cobra flags.
var tplOpts templateCreateOpts

// setupTemplateCreateFlags registers all flags for the template create command.
func setupTemplateCreateFlags(cmd *cobra.Command) {
	o := &tplOpts
	cmd.Flags().StringVarP(&o.Type, "type", "t", "sensor", "Template type: alarm_control_panel, binary_sensor, button, cover, fan, image, light, lock, number, select, sensor, switch, vacuum, weather")
	cmd.Flags().StringVar(&o.StateTemplate, "state", "", "State template (Jinja2)")
	cmd.Flags().StringVar(&o.Unit, "unit", "", "Unit of measurement (sensor)")
	cmd.Flags().StringVar(&o.DeviceClass, "device-class", "", "Device class (sensor, binary_sensor, cover)")
	cmd.Flags().StringVar(&o.StateClass, "state-class", "", "State class: measurement, total, total_increasing (sensor)")
	cmd.Flags().StringVar(&o.TurnOn, "turn-on", "", "Turn on action (switch, light, fan)")
	cmd.Flags().StringVar(&o.TurnOff, "turn-off", "", "Turn off action (switch, light, fan)")
	cmd.Flags().StringVar(&o.Press, "press", "", "Press action (button)")
	cmd.Flags().StringVar(&o.Open, "open", "", "Open action (cover, lock)")
	cmd.Flags().StringVar(&o.Close, "close", "", "Close action (cover)")
	cmd.Flags().StringVar(&o.Stop, "stop", "", "Stop action (cover, vacuum)")
	cmd.Flags().StringVar(&o.Position, "position", "", "Position template (cover)")
	cmd.Flags().StringVar(&o.SetPos, "set-position", "", "Set position action (cover)")
	cmd.Flags().StringVar(&o.Lock, "lock", "", "Lock action (lock)")
	cmd.Flags().StringVar(&o.Unlock, "unlock", "", "Unlock action (lock)")
	cmd.Flags().StringVar(&o.URL, "url", "", "URL template (image)")
	cmd.Flags().Float64Var(&o.Min, "min", 0, "Minimum value (number)")
	cmd.Flags().Float64Var(&o.Max, "max", 100, "Maximum value (number)")
	cmd.Flags().Float64Var(&o.Step, "step", 1, "Step value (number)")
	cmd.Flags().StringVar(&o.SetValue, "set-value", "", "Set value action (number)")
	cmd.Flags().StringSliceVar(&o.Options, "options", nil, "Options (select, comma-separated)")
	cmd.Flags().StringVar(&o.SelectOption, "select-option", "", "Select option action (select)")
	cmd.Flags().StringVar(&o.Condition, "condition", "", "Condition template (weather)")
	cmd.Flags().StringVar(&o.Temperature, "temperature", "", "Temperature template (weather), color temperature template (light: kelvin on current Core, mireds on older versions)")
	cmd.Flags().StringVar(&o.Humidity, "humidity", "", "Humidity template (weather)")
	cmd.Flags().StringVar(&o.Brightness, "brightness", "", "Brightness template (light)")
	cmd.Flags().StringVar(&o.SetBrightness, "set-brightness", "", "Set brightness action (light)")
	cmd.Flags().StringVar(&o.HS, "hs", "", "Hue/saturation color template (light)")
	cmd.Flags().StringVar(&o.SetHS, "set-hs", "", "Set hue/saturation color action (light)")
	cmd.Flags().StringVar(&o.SetTemperature, "set-temperature", "", "Set color temperature action (light)")
	cmd.Flags().StringVar(&o.Percentage, "percentage", "", "Percentage template (fan)")
	cmd.Flags().StringVar(&o.SetPct, "set-percentage", "", "Set percentage action (fan)")
	cmd.Flags().StringVar(&o.Start, "start", "", "Start action (vacuum)")
	cmd.Flags().StringVar(&o.Pause, "pause", "", "Pause action (vacuum)")
	cmd.Flags().StringVar(&o.ReturnToBase, "return-to-base", "", "Return to base action (vacuum)")
	cmd.Flags().StringVar(&o.Clean, "clean-spot", "", "Clean spot action (vacuum)")
	cmd.Flags().StringVar(&o.Locate, "locate", "", "Locate action (vacuum)")
	cmd.Flags().StringVar(&o.SetFanSpeed, "set-fan-speed", "", "Set fan speed action (vacuum)")
	cmd.Flags().StringVar(&o.FanSpeed, "fan-speed", "", "Fan speed template (vacuum)")
	cmd.Flags().StringSliceVar(&o.FanSpeeds, "fan-speeds", nil, "Supported fan speeds (vacuum, comma-separated); required with --fan-speed and --set-fan-speed")
}

// templateFormBuilders maps each template type to a function that populates
// the type-specific fields on the config-flow form data map. Each builder
// reads from the shared tplOpts struct.
var templateFormBuilders = map[string]func(m map[string]interface{}){
	"sensor": func(m map[string]interface{}) {
		setIf(m, "state", tplOpts.StateTemplate)
		setIf(m, "unit_of_measurement", tplOpts.Unit)
		setIf(m, "device_class", tplOpts.DeviceClass)
		setIf(m, "state_class", tplOpts.StateClass)
	},
	"binary_sensor": func(m map[string]interface{}) {
		setIf(m, "state", tplOpts.StateTemplate)
		setIf(m, "device_class", tplOpts.DeviceClass)
	},
	"alarm_control_panel": func(m map[string]interface{}) {
		setIf(m, "value_template", tplOpts.StateTemplate)
	},
	"switch": func(m map[string]interface{}) {
		setIf(m, "value_template", tplOpts.StateTemplate)
		setAction(m, "turn_on", tplOpts.TurnOn)
		setAction(m, "turn_off", tplOpts.TurnOff)
	},
	"button": func(m map[string]interface{}) {
		setAction(m, "press", tplOpts.Press)
	},
	"cover": func(m map[string]interface{}) {
		setIf(m, "state", tplOpts.StateTemplate)
		setIf(m, "device_class", tplOpts.DeviceClass)
		setIf(m, "position", tplOpts.Position)
		setAction(m, "open_cover", tplOpts.Open)
		setAction(m, "close_cover", tplOpts.Close)
		setAction(m, "stop_cover", tplOpts.Stop)
		setAction(m, "set_cover_position", tplOpts.SetPos)
	},
	"lock": func(m map[string]interface{}) {
		setIf(m, "state", tplOpts.StateTemplate)
		setAction(m, "lock", tplOpts.Lock)
		setAction(m, "unlock", tplOpts.Unlock)
		setAction(m, "open", tplOpts.Open)
	},
	"light": func(m map[string]interface{}) {
		setIf(m, "state", tplOpts.StateTemplate)
		setAction(m, "turn_on", tplOpts.TurnOn)
		setAction(m, "turn_off", tplOpts.TurnOff)
		setIf(m, "level", tplOpts.Brightness)
		setAction(m, "set_level", tplOpts.SetBrightness)
		setIf(m, "hs", tplOpts.HS)
		setAction(m, "set_hs", tplOpts.SetHS)
		setIf(m, "temperature", tplOpts.Temperature)
		setAction(m, "set_temperature", tplOpts.SetTemperature)
	},
	"fan": func(m map[string]interface{}) {
		setIf(m, "state", tplOpts.StateTemplate)
		setAction(m, "turn_on", tplOpts.TurnOn)
		setAction(m, "turn_off", tplOpts.TurnOff)
		setIf(m, "percentage", tplOpts.Percentage)
		setAction(m, "set_percentage", tplOpts.SetPct)
	},
	"vacuum": func(m map[string]interface{}) {
		setIf(m, "state", tplOpts.StateTemplate)
		setAction(m, "start", tplOpts.Start)
		setAction(m, "stop", tplOpts.Stop)
		setAction(m, "pause", tplOpts.Pause)
		setAction(m, "return_to_base", tplOpts.ReturnToBase)
		setAction(m, "clean_spot", tplOpts.Clean)
		setAction(m, "locate", tplOpts.Locate)
		setAction(m, "set_fan_speed", tplOpts.SetFanSpeed)
		setIf(m, "fan_speed", tplOpts.FanSpeed)
		if len(tplOpts.FanSpeeds) > 0 {
			m["fan_speeds"] = tplOpts.FanSpeeds
		}
	},
	"image": func(m map[string]interface{}) {
		setIf(m, "url", tplOpts.URL)
	},
	"number": func(m map[string]interface{}) {
		setIf(m, "state", tplOpts.StateTemplate)
		m["min"] = tplOpts.Min
		m["max"] = tplOpts.Max
		m["step"] = tplOpts.Step
		setAction(m, "set_value", tplOpts.SetValue)
	},
	"select": func(m map[string]interface{}) {
		setIf(m, "state", tplOpts.StateTemplate)
		if len(tplOpts.Options) > 0 {
			m["options"] = buildOptionsTemplate(tplOpts.Options)
		}
		setAction(m, "select_option", tplOpts.SelectOption)
	},
	"weather": func(m map[string]interface{}) {
		setIf(m, "condition", tplOpts.Condition)
		setIf(m, "temperature", tplOpts.Temperature)
		setIf(m, "humidity", tplOpts.Humidity)
	},
}

// setIf sets m[key] = value when value is non-empty.
func setIf(m map[string]interface{}, key, value string) {
	if value != "" {
		m[key] = value
	}
}

// setAction sets m[key] to an action sequence when value is non-empty.
func setAction(m map[string]interface{}, key, value string) {
	if value != "" {
		m[key] = buildActionSequence(value)
	}
}

// runTemplateCreate handles the template create command.
func runTemplateCreate(cmd *cobra.Command, args []string) error {
	name := args[0]
	textMode := getTextMode()

	builder, ok := templateFormBuilders[tplOpts.Type]
	if !ok {
		keys := make([]string, 0, len(templateFormBuilders))
		for k := range templateFormBuilders {
			keys = append(keys, k)
		}
		return fmt.Errorf("invalid template type: %s. Valid types: %s", tplOpts.Type, strings.Join(keys, ", "))
	}

	rest, err := getRESTClient()
	if err != nil {
		return err
	}

	flowID, err := configFlowStart(rest, "template")
	if err != nil {
		return err
	}

	// Menu step: select template type
	menuResult, err := rest.ConfigFlowStep(flowID, map[string]interface{}{
		"next_step_id": tplOpts.Type,
	})
	if err != nil {
		return fmt.Errorf("failed to select template type: %w", err)
	}
	if err := configFlowCheckAbort(menuResult); err != nil {
		return err
	}

	formData := map[string]interface{}{"name": name}
	builder(formData)
	if tplOpts.Type == "light" && tplOpts.Temperature != "" && offersKelvinTemperature(menuResult) {
		delete(formData, "temperature")
		formData["temperature_kelvin"] = tplOpts.Temperature
	}
	nestSections(menuResult, formData)

	finalResult, err := rest.ConfigFlowStep(flowID, formData)
	if err != nil {
		return fmt.Errorf("failed to create template entity: %w", err)
	}

	result, err := configFlowCheckFinal(finalResult)
	if err != nil {
		return err
	}
	result["type"] = tplOpts.Type

	output.PrintSuccess(result, textMode, fmt.Sprintf("Template %s '%s' created successfully.", tplOpts.Type, name))
	return nil
}

// New template lights use kelvin; older Core forms only accept temperature.
func offersKelvinTemperature(form map[string]any) bool {
	fields, _ := form["data_schema"].([]any)
	for _, field := range fields {
		item, _ := field.(map[string]any)
		if item["name"] == "temperature_kelvin" || offersKelvinTemperature(map[string]any{"data_schema": item["schema"]}) {
			return true
		}
	}
	return false
}

// nestSections moves the values in data into the form sections that hold their
// fields. Forms before Home Assistant 2027.1 have these fields at the top level.
func nestSections(form, data map[string]any) {
	fields, _ := form["data_schema"].([]any)
	for _, field := range fields {
		section, _ := field.(map[string]any)
		if section["type"] != "expandable" {
			continue
		}
		name, _ := section["name"].(string)
		sectionFields, _ := section["schema"].([]any)
		nested := map[string]any{}
		for _, sectionField := range sectionFields {
			item, _ := sectionField.(map[string]any)
			key, _ := item["name"].(string)
			if value, ok := data[key]; ok {
				nested[key] = value
				delete(data, key)
			}
		}
		if len(nested) > 0 {
			data[name] = nested
		}
	}
}

func buildOptionsTemplate(options []string) string {
	var items []string
	for _, opt := range options {
		items = append(items, fmt.Sprintf("'%s'", opt))
	}
	return fmt.Sprintf("{{ [%s] }}", strings.Join(items, ", "))
}

func buildActionSequence(action string) []map[string]interface{} {
	return []map[string]interface{}{
		{"action": action},
	}
}
