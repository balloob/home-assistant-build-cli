package cmd

import (
	"sync"
	"testing"

	"github.com/gorilla/websocket"
)

// The Supervisor labels a backup by the API path it came through, and Home
// Assistant always uses the partial one, so a backup with everything in it is
// still "partial" there. hab judges by content and shows the label beside.
func TestBackupGetReportsScope(t *testing.T) {
	var mu sync.Mutex
	supervisorKnows := true
	// What backup/details answers for "abc" and what /addons lists; set per case.
	details := map[string]any{}
	installed := []any{}

	fakeHA(t, func(conn *websocket.Conn, msg map[string]any) {
		switch msg["type"] {
		case "backup/details":
			mu.Lock()
			reply := details
			mu.Unlock()
			wsResult(conn, msg, map[string]any{"backup": reply})
		case "supervisor/api":
			mu.Lock()
			known := supervisorKnows
			mu.Unlock()
			if !known {
				_ = conn.WriteJSON(map[string]any{"id": msg["id"], "type": "result", "success": false, "error": map[string]any{"code": "unknown_command", "message": "not supervised"}})
				return
			}
			switch msg["endpoint"] {
			case "/backups/info":
				wsResult(conn, msg, map[string]any{"backups": []any{
					map[string]any{"slug": "other", "type": "partial"},
					map[string]any{"slug": "abc", "type": "partial"},
				}})
			case "/addons":
				mu.Lock()
				list := installed
				mu.Unlock()
				wsResult(conn, msg, map[string]any{"addons": list})
			default:
				wsResult(conn, msg, map[string]any{})
			}
		default:
			wsResult(conn, msg, map[string]any{})
		}
	}, nil)

	set := func(d map[string]any, installedSlugs ...string) {
		mu.Lock()
		defer mu.Unlock()
		details = d
		installed = nil
		for _, slug := range installedSlugs {
			installed = append(installed, map[string]any{"slug": slug})
		}
	}
	get := func(t *testing.T) map[string]any {
		t.Helper()
		out, err := executeRoot(t, "backup", "get", "abc")
		if err != nil {
			t.Fatal(err)
		}
		return jsonOutput(t, out)["data"].(map[string]any)
	}
	twoAddons := []any{map[string]any{"slug": "core_mosquitto"}, map[string]any{"slug": "core_ssh"}}
	allFolders := []any{"ssl", "media", "share", "addons/local"}

	// Every installed add-on, one folder short: partial, and the Supervisor agrees.
	set(map[string]any{"backup_id": "abc", "addons": twoAddons, "folders": []any{"ssl"}, "homeassistant_included": true}, "core_mosquitto", "core_ssh")
	if data := get(t); data["app_count"] != float64(2) || data["folder_count"] != float64(1) || data["type"] != "partial" || data["supervisor_type"] != "partial" {
		t.Fatalf("folder short = %v", data)
	}

	// Complete by content: full, whatever the Supervisor's label says.
	set(map[string]any{"backup_id": "abc", "addons": twoAddons, "folders": allFolders, "homeassistant_included": true}, "core_mosquitto", "core_ssh")
	if data := get(t); data["type"] != "full" || data["supervisor_type"] != "partial" || data["folder_count"] != float64(4) {
		t.Fatalf("complete = %v", data)
	}

	// An installed add-on missing: partial.
	set(map[string]any{"backup_id": "abc", "addons": twoAddons[:1], "folders": allFolders, "homeassistant_included": true}, "core_mosquitto", "core_ssh")
	if data := get(t); data["type"] != "partial" {
		t.Fatalf("add-on missing = %v", data)
	}

	// Everything but the configuration: partial.
	set(map[string]any{"backup_id": "abc", "addons": twoAddons, "folders": allFolders, "homeassistant_included": false}, "core_mosquitto", "core_ssh")
	if data := get(t); data["type"] != "partial" {
		t.Fatalf("configuration missing = %v", data)
	}

	// No Supervisor to ask: the counts stay, the type is unknown rather than guessed.
	mu.Lock()
	supervisorKnows = false
	mu.Unlock()
	set(map[string]any{"backup_id": "abc", "addons": twoAddons, "folders": []any{"ssl"}, "homeassistant_included": true})
	if data := get(t); data["app_count"] != float64(2) || data["folder_count"] != float64(1) || data["type"] != "unknown" {
		t.Fatalf("unsupervised = %v", data)
	}
	if _, labelled := get(t)["supervisor_type"]; labelled {
		t.Fatal("supervisor_type must not appear without a Supervisor")
	}
}
