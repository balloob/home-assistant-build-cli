package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gorilla/websocket"
)

func TestNextGroupMembers(t *testing.T) {
	current := []string{"light.a", "light.b", "light.lamp"}
	for _, tc := range []struct {
		name                  string
		opts                  groupUpdateOptions
		wantNext, added, down []string
		wantErr               string
	}{
		{name: "replace", opts: groupUpdateOptions{members: []string{"light.b", "light.a"}}, wantNext: []string{"light.b", "light.a"}, added: []string{}, down: []string{"light.lamp"}},
		{name: "replace dedupes", opts: groupUpdateOptions{members: []string{"light.a", "light.a"}}, wantNext: []string{"light.a"}, added: []string{}, down: []string{"light.b", "light.lamp"}},
		{name: "remove", opts: groupUpdateOptions{remove: []string{"light.lamp"}}, wantNext: []string{"light.a", "light.b"}, added: []string{}, down: []string{"light.lamp"}},
		{name: "add keeps order", opts: groupUpdateOptions{add: []string{"light.c", "light.a"}}, wantNext: []string{"light.a", "light.b", "light.lamp", "light.c"}, added: []string{"light.c"}, down: []string{}},
		// removed is reported in the group's current order, not flag order
		{name: "add and remove", opts: groupUpdateOptions{add: []string{"light.c"}, remove: []string{"light.lamp", "light.a"}}, wantNext: []string{"light.b", "light.c"}, added: []string{"light.c"}, down: []string{"light.a", "light.lamp"}},
		{name: "remove a non-member", opts: groupUpdateOptions{remove: []string{"light.nope"}}, wantErr: "light.nope is not a member"},
		{name: "no flags", opts: groupUpdateOptions{}, wantErr: "provide --members, --add or --remove"},
		{name: "replace plus add", opts: groupUpdateOptions{members: []string{"light.a"}, add: []string{"light.c"}}, wantErr: "do not combine"},
		{name: "not an entity id", opts: groupUpdateOptions{add: []string{"lamp"}}, wantErr: "not an entity ID"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next, added, removed, err := nextGroupMembers(current, tc.opts)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			// Nothing added or removed is reported as an empty list.
			if !slices.Equal(next, tc.wantNext) || !slices.Equal(added, tc.added) || !slices.Equal(removed, tc.down) {
				t.Fatalf("next=%v added=%v removed=%v, want %v %v %v", next, added, removed, tc.wantNext, tc.added, tc.down)
			}
		})
	}
}

// lightGroupOptionsForm is the options form Home Assistant shows for a light
// group helper, as returned by config/config_entries/options/flow.
const lightGroupOptionsForm = `[
 {"name":"entities","required":true,"selector":{"entity":{"domain":["light"],"multiple":true}},
  "description":{"suggested_value":["light.a","light.b"]}},
 {"name":"hide_members","required":true,"selector":{"boolean":{}},"default":false,"description":{"suggested_value":true}},
 {"name":"all","required":true,"selector":{"boolean":{}},"default":false,"description":{"suggested_value":false}}
]`

func TestGroupOptionsPayload(t *testing.T) {
	var schema any
	if err := json.Unmarshal([]byte(lightGroupOptionsForm), &schema); err != nil {
		t.Fatal(err)
	}
	payload, err := groupOptionsPayload(schema, []string{"light.b", "light.c"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(payload, map[string]any{"entities": []string{"light.b", "light.c"}, "hide_members": true, "all": false}) {
		t.Fatalf("payload = %v: the new members, every other option kept (false is a value, not a gap)", payload)
	}

	// A later step keeps the suggested members instead of setting them again.
	payload, err = groupOptionsPayload(schema, []string{"light.b", "light.c"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(payload["entities"], []any{"light.a", "light.b"}) {
		t.Fatalf("later step payload = %v", payload)
	}

	// A required field with neither a suggested value nor a default cannot be kept.
	if err := json.Unmarshal([]byte(`[{"name":"entities","required":true,"description":{"suggested_value":["light.a"]}},{"name":"mode","required":true}]`), &schema); err != nil {
		t.Fatal(err)
	}
	if _, err := groupOptionsPayload(schema, []string{"light.a"}, true); err == nil || !strings.Contains(err.Error(), `"mode"`) {
		t.Fatalf("a required field without a value must be refused, got %v", err)
	}

	// The first step must be the member form.
	if err := json.Unmarshal([]byte(`[{"name":"mode","required":true,"default":"x"}]`), &schema); err != nil {
		t.Fatal(err)
	}
	if _, err := groupOptionsPayload(schema, []string{"light.a"}, true); err == nil || !strings.Contains(err.Error(), "no entities field") {
		t.Fatalf("a form without the entities field must be refused, got %v", err)
	}
}

// fakeGroupHA answers the reads a group update does and records what it
// submits. Members change only when the fake applies a submitted form, so a
// test can make the read-back fail by not applying.
type fakeGroupHA struct {
	mu          sync.Mutex
	groupEntity string
	members     map[string][]string
	entries     map[string]map[string]any
	entityEntry map[string]string
	applies     bool
	submitted   []map[string]any
	started     int
	aborted     int
}

func (f *fakeGroupHA) ws(conn *websocket.Conn, msg map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch msg["type"] {
	case "config/entity_registry/get":
		entityID, _ := msg["entity_id"].(string)
		wsResult(conn, msg, map[string]any{"entity_id": entityID, "config_entry_id": f.entityEntry[entityID]})
	case "config_entries/get_single":
		entryID, _ := msg["entry_id"].(string)
		if entry, ok := f.entries[entryID]; ok {
			wsResult(conn, msg, map[string]any{"config_entry": entry})
			return
		}
		_ = conn.WriteJSON(map[string]any{"id": msg["id"], "type": "result", "success": false, "error": map[string]any{"code": "not_found", "message": "no such entry"}})
	default:
		wsResult(conn, msg, map[string]any{})
	}
}

func (f *fakeGroupHA) rest(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	reply := func(status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	switch {
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/states/"):
		entityID := strings.TrimPrefix(r.URL.Path, "/api/states/")
		reply(http.StatusOK, map[string]any{"entity_id": entityID, "state": "off", "attributes": map[string]any{"entity_id": f.members[entityID]}})
	case r.Method == http.MethodPost && r.URL.Path == "/api/config/config_entries/options/flow":
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.started++
		handler, _ := body["handler"].(string)
		if _, ok := f.entries[handler]; !ok {
			reply(http.StatusBadRequest, map[string]any{"message": "invalid handler"})
			return
		}
		reply(http.StatusOK, map[string]any{"type": "form", "flow_id": "f1", "handler": handler, "step_id": "light", "last_step": true, "data_schema": json.RawMessage(lightGroupOptionsForm)})
	case r.Method == http.MethodPost && r.URL.Path == "/api/config/config_entries/options/flow/f1":
		var body map[string]any
		data, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(data, &body)
		f.submitted = append(f.submitted, body)
		if f.applies {
			members := []string{}
			for _, member := range body["entities"].([]any) {
				members = append(members, member.(string))
			}
			f.members[f.groupEntity] = members
		}
		reply(http.StatusOK, map[string]any{"type": "create_entry", "flow_id": "f1", "result": map[string]any{"entry_id": "G1", "title": "Lights"}})
	case r.Method == http.MethodDelete && r.URL.Path == "/api/config/config_entries/options/flow/f1":
		f.aborted++
		reply(http.StatusOK, map[string]any{"message": "Flow aborted"})
	default:
		http.NotFound(w, r)
	}
}

// An unavailable group has no member list in its state. Treating that as an
// empty group would make --add drop every saved member.
func TestHelperGroupUpdateUnavailableGroup(t *testing.T) {
	fake := &fakeGroupHA{
		groupEntity: "light.hall",
		members:     map[string][]string{},
		entries:     map[string]map[string]any{"G1": {"entry_id": "G1", "domain": "group", "title": "Hall"}},
		entityEntry: map[string]string{"light.hall": "G1"},
		applies:     true,
	}
	fakeHA(t, fake.ws, fake.rest)
	helperGroupUpdate = groupUpdateOptions{}
	helperGroupUpdatePlan, helperGroupUpdateDryRun = false, false

	if _, err := executeRoot(t, "helper", "group", "update", "light.hall", "--add", "light.c"); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.submitted) != 1 || !reflect.DeepEqual(fake.submitted[0]["entities"], []any{"light.a", "light.b", "light.c"}) {
		t.Fatalf("submitted = %v, want the saved members and the new one", fake.submitted)
	}
	if fake.aborted != 1 {
		t.Fatalf("aborted = %d, want the flow that read the members closed", fake.aborted)
	}
}

func TestHelperGroupUpdate(t *testing.T) {
	fake := &fakeGroupHA{
		groupEntity: "light.living_room_lights",
		members:     map[string][]string{"light.living_room_lights": {"light.a", "light.b", "light.lamp"}},
		entries:     map[string]map[string]any{"G1": {"entry_id": "G1", "domain": "group", "title": "Living Room Lights"}, "T1": {"entry_id": "T1", "domain": "template", "title": "A template"}},
		entityEntry: map[string]string{"light.living_room_lights": "G1", "sensor.tpl": "T1"},
		applies:     true,
	}
	fakeHA(t, fake.ws, fake.rest)
	reset := func() {
		helperGroupUpdate = groupUpdateOptions{}
		helperGroupUpdatePlan, helperGroupUpdateDryRun = false, false
	}
	snapshot := func() (started, aborted int, submitted []map[string]any) {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return fake.started, fake.aborted, append([]map[string]any(nil), fake.submitted...)
	}

	// The plan shows both lists and changes nothing.
	reset()
	out, err := executeRoot(t, "helper", "group", "update", "light.living_room_lights", "--remove", "light.lamp", "--plan")
	if err != nil {
		t.Fatal(err)
	}
	plan := jsonOutput(t, out)["data"].(map[string]any)
	if plan["would_change"] != true || !reflect.DeepEqual(plan["inputs"].(map[string]any)["members_after"], []any{"light.a", "light.b"}) || !reflect.DeepEqual(plan["inputs"].(map[string]any)["removed"], []any{"light.lamp"}) {
		t.Fatalf("plan = %v", plan)
	}
	if started, _, _ := snapshot(); started != 0 {
		t.Fatalf("a plan must not start the options flow (started %d)", started)
	}

	// A real edit: the member list is submitted with the other options kept, then read back.
	reset()
	out, err = executeRoot(t, "helper", "group", "update", "light.living_room_lights", "--remove", "light.lamp")
	if err != nil {
		t.Fatal(err)
	}
	data := jsonOutput(t, out)["data"].(map[string]any)
	if data["saved"] != true || data["verified"] != true || data["changed"] != true || data["config_entry_id"] != "G1" || data["title"] != "Living Room Lights" {
		t.Fatalf("result = %v", data)
	}
	started, aborted, submitted := snapshot()
	if started != 1 || aborted != 0 || len(submitted) != 1 {
		t.Fatalf("started=%d aborted=%d submitted=%d", started, aborted, len(submitted))
	}
	if !reflect.DeepEqual(submitted[0]["entities"], []any{"light.a", "light.b"}) || submitted[0]["hide_members"] != true || submitted[0]["all"] != false {
		t.Fatalf("submitted = %v", submitted[0])
	}
	if _, extra := submitted[0]["handler"]; extra {
		t.Fatal("the submit must carry form fields only; a repeated handler is rejected by Home Assistant")
	}

	// The fake now holds two members: add one and reorder with --members.
	reset()
	if _, err := executeRoot(t, "helper", "group", "update", "light.living_room_lights", "--add", "light.c"); err != nil {
		t.Fatal(err)
	}
	_, _, submitted = snapshot()
	if !reflect.DeepEqual(submitted[1]["entities"], []any{"light.a", "light.b", "light.c"}) {
		t.Fatalf("add submitted = %v", submitted[1])
	}

	// Nothing to do: no flow is started.
	reset()
	before, _, _ := snapshot()
	out, err = executeRoot(t, "helper", "group", "update", "light.living_room_lights", "--add", "light.c")
	if err != nil {
		t.Fatal(err)
	}
	if data := jsonOutput(t, out)["data"].(map[string]any); data["changed"] != false || data["saved"] != false {
		t.Fatalf("unchanged result = %v", data)
	}
	if after, _, _ := snapshot(); after != before {
		t.Fatal("an unchanged list must not start the options flow")
	}

	// Refusals never reach the flow.
	for _, args := range [][]string{
		{"--remove", "light.nope"},
		{"--members", "light.a", "--add", "light.b"},
	} {
		reset()
		before, _, _ = snapshot()
		if _, err := executeRoot(t, append([]string{"helper", "group", "update", "light.living_room_lights"}, args...)...); err == nil {
			t.Fatalf("%v must be refused", args)
		}
		if after, _, _ := snapshot(); after != before {
			t.Fatalf("%v must not start the options flow", args)
		}
	}
	reset()
	before, _, _ = snapshot()
	_, err = executeRoot(t, "helper", "group", "update", "sensor.tpl", "--add", "sensor.other")
	if err == nil || !strings.Contains(err.Error(), "not a group helper") {
		t.Fatalf("a non-group helper must be refused, got %v", err)
	}
	if after, _, _ := snapshot(); after != before {
		t.Fatal("a refused entity must not start the options flow")
	}

	// Saved but not visible: the state never shows the new members.
	fake.mu.Lock()
	fake.applies = false
	fake.mu.Unlock()
	reset()
	previous := groupUpdateVerifyAttempts
	groupUpdateVerifyAttempts = 2
	t.Cleanup(func() { groupUpdateVerifyAttempts = previous })
	out, err = executeRoot(t, "helper", "group", "update", "light.living_room_lights", "--remove", "light.c")
	if err != nil {
		t.Fatal(err)
	}
	if data := jsonOutput(t, out)["data"].(map[string]any); data["saved"] != true || data["verified"] != false {
		t.Fatalf("unverified result = %v", data)
	}
}
