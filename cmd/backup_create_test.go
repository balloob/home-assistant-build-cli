package cmd

import (
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/home-assistant/hab/client"
)

type fakeBackupAgents struct {
	agentIDs []string
}

func (f fakeBackupAgents) BackupAgentsInfo() (map[string]interface{}, error) {
	agents := []interface{}{}
	for _, id := range f.agentIDs {
		agents = append(agents, map[string]interface{}{"agent_id": id, "name": id})
	}
	return map[string]interface{}{"agents": agents}, nil
}

func TestFindLocalBackupAgent(t *testing.T) {
	tests := []struct {
		name     string
		agentIDs []string
		want     string
		wantErr  bool
	}{
		{name: "core", agentIDs: []string{"cloud.cloud", "backup.local"}, want: "backup.local"},
		{name: "supervisor", agentIDs: []string{"backup.local", "hassio.local"}, want: "hassio.local"},
		{name: "none", agentIDs: []string{"cloud.cloud"}, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := findLocalBackupAgent(fakeBackupAgents{agentIDs: tt.agentIDs})
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestBackupGenerateParams(t *testing.T) {
	agents := []string{"hassio.local"}
	for _, tc := range []struct {
		name                  string
		full                  bool
		addons, folders       []string
		want                  map[string]interface{}
		wantErr               string
		skipScopeCombinations bool
	}{
		{name: "configuration only by default", want: map[string]interface{}{"agent_ids": agents, "name": "n"}},
		{name: "full", full: true, want: map[string]interface{}{
			"agent_ids": agents, "name": "n", "include_all_addons": true, "include_homeassistant": true,
			"include_folders": []string{"share", "addons/local", "ssl", "media"},
		}},
		{name: "addons", addons: []string{"core_mosquitto", "a0d7b954_ssh"}, want: map[string]interface{}{
			"agent_ids": agents, "name": "n", "include_addons": []string{"core_mosquitto", "a0d7b954_ssh"}, "include_homeassistant": true,
		}},
		{name: "folders", folders: []string{"ssl", "share"}, want: map[string]interface{}{
			"agent_ids": agents, "name": "n", "include_folders": []string{"ssl", "share"}, "include_homeassistant": true,
		}},
		{name: "full with addons", full: true, addons: []string{"core_mosquitto"}, wantErr: "do not combine"},
		{name: "full with folders", full: true, folders: []string{"ssl"}, wantErr: "do not combine"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			params, err := backupGenerateParams(agents, "n", tc.full, tc.addons, tc.folders)
			if tc.wantErr != "" {
				if err == nil || err.Error() != tc.wantErr && !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(params, tc.want) {
				t.Fatalf("params = %v, want %v", params, tc.want)
			}
		})
	}
}

func TestBackupCreateScopeReachesTheServer(t *testing.T) {
	var mu sync.Mutex
	var generated []map[string]any
	background := false
	fakeHA(t, func(conn *websocket.Conn, msg map[string]any) {
		switch msg["type"] {
		case "backup/agents/info":
			wsResult(conn, msg, map[string]any{"agents": []any{map[string]any{"agent_id": "hassio.local"}}})
		case "backup/generate":
			mu.Lock()
			generated = append(generated, msg)
			mu.Unlock()
			if background {
				wsResult(conn, msg, map[string]any{"backup_job_id": "job-1"})
				return
			}
			wsResult(conn, msg, map[string]any{"backup_id": "abc", "addons": []any{}})
		default:
			wsResult(conn, msg, map[string]any{})
		}
	}, nil)
	reset := func() {
		backupCreateAgents, backupCreateFull, backupCreateAddons, backupCreateFolders = nil, false, nil, nil
		backupCreatePlan, backupCreateDryRun = false, false
	}
	sent := func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string]any(nil), generated...)
	}

	reset()
	out, err := executeRoot(t, "backup", "create", "before upgrade", "--full")
	if err != nil {
		t.Fatal(err)
	}
	data := jsonOutput(t, out)["data"].(map[string]any)
	if scope := data["requested"].(map[string]any); scope["type"] != "full" || scope["addons"] != "all" || data["backup_id"] != "abc" {
		t.Fatalf("result = %v", data)
	}
	if got := sent(); len(got) != 1 || got[0]["include_all_addons"] != true || got[0]["include_homeassistant"] != true ||
		!reflect.DeepEqual(got[0]["include_folders"], []any{"share", "addons/local", "ssl", "media"}) || got[0]["name"] != "before upgrade" {
		t.Fatalf("backup/generate = %v", got)
	}

	// The plan states the scope and sends nothing.
	reset()
	before := len(sent())
	out, err = executeRoot(t, "backup", "create", "--full", "--plan")
	if err != nil {
		t.Fatal(err)
	}
	if target := jsonOutput(t, out)["data"].(map[string]any)["target"].(map[string]any); target["type"] != "full" || target["addons"] != "all" || len(target["folders"].([]any)) != 4 {
		t.Fatalf("plan target = %v", target)
	}
	if len(sent()) != before {
		t.Fatal("a plan must not generate a backup")
	}

	// No scope flags: the configuration-only message earlier versions sent.
	reset()
	if _, err := executeRoot(t, "backup", "create"); err != nil {
		t.Fatal(err)
	}
	if got := sent(); len(got) != 2 {
		t.Fatalf("generated = %v", got)
	} else {
		for key, value := range got[1] {
			if len(key) > 8 && key[:8] == "include_" {
				t.Fatalf("the default backup must not send scope fields, got %s=%v", key, value)
			}
		}
	}

	// Current Home Assistant answers with a job ID and writes the backup in the background.
	background = true
	reset()
	out, err = executeRoot(t, "backup", "create", "--full")
	if err != nil {
		t.Fatal(err)
	}
	envelope := jsonOutput(t, out)
	if message, _ := envelope["message"].(string); !strings.Contains(message, "being written in the background (job job-1)") {
		t.Fatalf("message = %v", envelope["message"])
	}
	if next, _ := envelope["next_suggested_commands"].([]any); len(next) != 1 || next[0] != "hab backup list --json" {
		t.Fatalf("next_suggested_commands = %v", next)
	}
	background = false

	// Contradictory flags never reach the server.
	reset()
	before = len(sent())
	if _, err := executeRoot(t, "backup", "create", "--full", "--addons", "core_mosquitto"); err == nil {
		t.Fatal("--full with --addons must be refused")
	}
	if len(sent()) != before {
		t.Fatal("a refused create must not reach the server")
	}
}

// backup/generate is one request Home Assistant answers when the backup is
// done. With the client's 30 s default every real backup was reported as
// timed out; the command now waits, and a backup that outlives the wait is an
// unknown outcome, not a failure.
func TestBackupCreateWaitsForTheBackup(t *testing.T) {
	// Flag values persist on the package-level command across tests.
	backupCreateAgents, backupCreateFull, backupCreateAddons, backupCreateFolders = nil, false, nil, nil
	backupCreatePlan, backupCreateDryRun = false, false
	if def := backupCreateCmd.Flags().Lookup("timeout").DefValue; def != "30m0s" {
		t.Fatalf("--timeout default = %s, want 30m0s", def)
	}
	fakeHA(t, func(conn *websocket.Conn, msg map[string]any) {
		switch msg["type"] {
		case "backup/agents/info":
			wsResult(conn, msg, map[string]any{"agents": []any{map[string]any{"agent_id": "hassio.local"}}})
		case "backup/generate":
			// Never answered: the backup is still running.
		default:
			wsResult(conn, msg, map[string]any{})
		}
	}, nil)

	_, err := executeRoot(t, "backup", "create", "--timeout", "1s")
	if err == nil {
		t.Fatal("a backup that outlives --timeout must be reported")
	}
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != client.ErrCodeTimeout || apiErr.Category != "unknown_outcome" {
		t.Fatalf("err = %v, want TIMEOUT / unknown_outcome", err)
	}

	_, err = executeRoot(t, "backup", "create", "--timeout", "0s")
	if err == nil || !strings.Contains(err.Error(), "--timeout must be positive") {
		t.Fatalf("err = %v, want the --timeout check", err)
	}
}
