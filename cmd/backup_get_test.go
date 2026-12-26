package cmd

import (
	"testing"

	"github.com/gorilla/websocket"
)

func TestBackupGetReportsScope(t *testing.T) {
	supervisorKnows := true
	fakeHA(t, func(conn *websocket.Conn, msg map[string]any) {
		switch msg["type"] {
		case "backup/details":
			wsResult(conn, msg, map[string]any{"backup": map[string]any{
				"backup_id": "abc", "name": "Full backup",
				"addons":                 []any{map[string]any{"slug": "core_mosquitto"}, map[string]any{"slug": "core_ssh"}},
				"folders":                []any{"ssl"},
				"homeassistant_included": true,
			}})
		case "supervisor/api":
			if !supervisorKnows {
				_ = conn.WriteJSON(map[string]any{"id": msg["id"], "type": "result", "success": false, "error": map[string]any{"code": "unknown_command", "message": "not supervised"}})
				return
			}
			wsResult(conn, msg, map[string]any{"backups": []any{
				map[string]any{"slug": "other", "type": "partial"},
				map[string]any{"slug": "abc", "type": "full"},
			}})
		default:
			wsResult(conn, msg, map[string]any{})
		}
	}, nil)

	out, err := executeRoot(t, "backup", "get", "abc")
	if err != nil {
		t.Fatal(err)
	}
	data := jsonOutput(t, out)["data"].(map[string]any)
	if data["app_count"] != float64(2) || data["folder_count"] != float64(1) || data["type"] != "full" {
		t.Fatalf("details = %v", data)
	}

	// No Supervisor to ask: the counts stay, the type is unknown rather than guessed.
	supervisorKnows = false
	out, err = executeRoot(t, "backup", "get", "abc")
	if err != nil {
		t.Fatal(err)
	}
	if data := jsonOutput(t, out)["data"].(map[string]any); data["app_count"] != float64(2) || data["folder_count"] != float64(1) || data["type"] != "unknown" {
		t.Fatalf("unsupervised details = %v", data)
	}
}
