package cmd

import (
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/gorilla/websocket"
)

func TestIsHelperConfigEntryDomain(t *testing.T) {
	for domain, want := range map[string]bool{
		"group": true, "template": true, "threshold": true, "local_todo": true, // in the helper registry
		"generic_thermostat": true, "switch_as_x": true, // helper UI only
		"zha": false, "light": false, "counter": false, "mqtt": false,
	} {
		if got := isHelperConfigEntryDomain(domain); got != want {
			t.Errorf("isHelperConfigEntryDomain(%q) = %v, want %v", domain, got, want)
		}
	}
}

type fakeEntryResolver struct {
	entity string
	// entries maps entry ID to the entry; domain "missing" means no such entry.
	entries map[string]map[string]interface{}
	err     error
}

func (f fakeEntryResolver) ResolveEntityToConfigEntry(entityID string) (string, error) {
	return f.entity, f.err
}

func (f fakeEntryResolver) ConfigEntryGet(entryID string) (map[string]interface{}, error) {
	entry, ok := f.entries[entryID]
	if !ok {
		return nil, errors.New("config entry not found")
	}
	return entry, nil
}

func TestResolveHelperConfigEntry(t *testing.T) {
	thermostat := map[string]interface{}{"entry_id": "E1", "domain": "generic_thermostat", "title": "Hall"}
	zigbee := map[string]interface{}{"entry_id": "E2", "domain": "zha", "title": "Zigbee coordinator"}
	resolver := fakeEntryResolver{entries: map[string]map[string]interface{}{"E1": thermostat, "E2": zigbee}}

	entry, err := resolveHelperConfigEntry(fakeEntryResolver{entity: "E1", entries: resolver.entries}, "climate.hall_thermostat", "")
	if err != nil || entry["domain"] != "generic_thermostat" || entry["entry_id"] != "E1" {
		t.Fatalf("any helper domain: %v %v", entry, err)
	}
	if _, err := resolveHelperConfigEntry(fakeEntryResolver{entity: "E2", entries: resolver.entries}, "light.zigbee_bulb", ""); err == nil || !strings.Contains(err.Error(), "zha integration") || !strings.Contains(err.Error(), "not a helper") {
		t.Fatalf("a device integration must be refused by name, got %v", err)
	}
	if _, err := resolveHelperConfigEntry(fakeEntryResolver{entity: "E2", entries: resolver.entries}, "light.zigbee_bulb", "group"); err == nil || !strings.Contains(err.Error(), "not a group helper") {
		t.Fatalf("a typed lookup must refuse another integration, got %v", err)
	}
	if _, err := resolveHelperConfigEntry(fakeEntryResolver{entity: "E1", entries: resolver.entries}, "climate.hall_thermostat", "group"); err == nil || !strings.Contains(err.Error(), "not a group helper") {
		t.Fatalf("a typed lookup must refuse another helper type, got %v", err)
	}
	if _, err := resolveHelperConfigEntry(fakeEntryResolver{entity: "", entries: resolver.entries}, "light.yaml_group", ""); err == nil || !strings.Contains(err.Error(), "does not have a config entry") {
		t.Fatalf("an entity without a config entry must be refused, got %v", err)
	}
	if entry, err := resolveHelperConfigEntry(fakeEntryResolver{entries: resolver.entries}, "E1", "generic_thermostat"); err != nil || entry["entry_id"] != "E1" {
		t.Fatalf("an entry ID is read directly: %v %v", entry, err)
	}
	if _, err := resolveHelperConfigEntry(fakeEntryResolver{entries: resolver.entries}, "E2", "generic_thermostat"); err == nil {
		t.Fatal("an entry ID of another integration must be refused for a typed lookup")
	}
}

// helperEntryWS answers the two reads a helper delete performs before deleting
// a config-entry helper: the entity registry entry and the config entry.
func helperEntryWS() func(*websocket.Conn, map[string]any) {
	return func(conn *websocket.Conn, msg map[string]any) {
		entityEntry := map[string]string{"climate.hall_thermostat": "E1", "light.zigbee_bulb": "E2"}
		switch msg["type"] {
		case "config/entity_registry/get":
			wsResult(conn, msg, map[string]any{"entity_id": msg["entity_id"], "config_entry_id": entityEntry[msg["entity_id"].(string)]})
		case "config_entries/get_single":
			entries := map[string]map[string]any{
				"E1": {"entry_id": "E1", "domain": "generic_thermostat", "title": "Hall thermostat"},
				"E2": {"entry_id": "E2", "domain": "zha", "title": "Zigbee coordinator"},
			}
			wsResult(conn, msg, map[string]any{"config_entry": entries[msg["entry_id"].(string)]})
		default:
			wsResult(conn, msg, map[string]any{})
		}
	}
}

func TestHelperDeleteAcceptsEveryConfigEntryHelper(t *testing.T) {
	// Cobra flag values persist on the package-level command, so every run
	// starts from the defaults the real CLI would have.
	reset := func() { helperDeleteForce, helperDeletePlan, helperDeleteDryRun = false, false, false }
	var mu sync.Mutex
	var deleted []string
	fakeHA(t, helperEntryWS(), func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/config/config_entries/entry/") {
			mu.Lock()
			deleted = append(deleted, strings.TrimPrefix(r.URL.Path, "/api/config/config_entries/entry/"))
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	})
	deletedSoFar := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), deleted...)
	}

	// The plan resolves first, so it names the entry and its integration.
	reset()
	out, err := executeRoot(t, "helper", "delete", "climate.hall_thermostat", "--plan")
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	target := jsonOutput(t, out)["data"].(map[string]any)["target"].(map[string]any)
	if target["type"] != "generic_thermostat" || target["config_entry_id"] != "E1" || target["title"] != "Hall thermostat" {
		t.Fatalf("plan target = %v", target)
	}
	if got := deletedSoFar(); len(got) != 0 {
		t.Fatalf("a plan must not delete, got %v", got)
	}

	reset()
	out, err = executeRoot(t, "helper", "delete", "climate.hall_thermostat", "--force")
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	data := jsonOutput(t, out)["data"].(map[string]any)
	if data["deleted"] != true || data["type"] != "generic_thermostat" || data["config_entry_id"] != "E1" {
		t.Fatalf("delete result = %v", data)
	}
	if got := deletedSoFar(); len(got) != 1 || got[0] != "E1" {
		t.Fatalf("deleted = %v, want [E1]", got)
	}

	// A light on a Zigbee device is in a domain the old code accepted as a group helper.
	reset()
	_, err = executeRoot(t, "helper", "delete", "light.zigbee_bulb", "--force")
	if err == nil || !strings.Contains(err.Error(), "zha integration") {
		t.Fatalf("a device entity must be refused, got %v", err)
	}
	if got := deletedSoFar(); len(got) != 1 {
		t.Fatalf("a refused delete must not reach the REST API, deleted = %v", got)
	}
}
