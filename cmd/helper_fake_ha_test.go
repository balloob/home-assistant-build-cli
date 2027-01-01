package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/home-assistant/hab/auth"
)

// fakeHA stands in for one Home Assistant for the helper and backup command
// tests: it upgrades /api/websocket and answers any number of commands through
// ws (keyed on the message), and routes every other request to rest (nil means
// 404). Credentials come from the environment the way the other command tests
// do it, so getWSClient() and getRESTClient() both land here.
func fakeHA(t *testing.T, ws func(conn *websocket.Conn, msg map[string]any), rest http.HandlerFunc) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/websocket" {
			conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer func() { _ = conn.Close() }()
			if err := conn.WriteJSON(map[string]any{"type": "auth_required"}); err != nil {
				return
			}
			var auth map[string]any
			if err := conn.ReadJSON(&auth); err != nil {
				return
			}
			if err := conn.WriteJSON(map[string]any{"type": "auth_ok"}); err != nil {
				return
			}
			for {
				var msg map[string]any
				if err := conn.ReadJSON(&msg); err != nil {
					return
				}
				ws(conn, msg)
			}
		}
		if rest != nil {
			rest(w, r)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)
	t.Setenv("HAB_URL", server.URL)
	t.Setenv("HAB_TOKEN", "app-test-token")
	previous := getAuthManager()
	cachedAuthMgr = auth.NewManager(t.TempDir())
	t.Cleanup(func() { cachedAuthMgr = previous })
}

// executeRoot runs a command by its full path the way the CLI does. Executing
// a subcommand object directly re-routes to rootCmd anyway, so go there on
// purpose; the root's pre-run skips its update check for non-interactive
// output, and the default commands cobra adds on first execution are removed
// again so other tests see the tree they expect.
func executeRoot(t *testing.T, args ...string) (string, error) {
	t.Helper()
	before := rootCmd.Commands()
	t.Cleanup(func() {
		for _, added := range rootCmd.Commands() {
			if !slices.Contains(before, added) {
				rootCmd.RemoveCommand(added)
			}
		}
		commandStarted = false
		rootCmd.SetArgs(nil)
	})
	commandStarted = false
	return executeAppTest(t, rootCmd, args...)
}

// wsResult answers one WebSocket command with a successful result payload.
func wsResult(conn *websocket.Conn, msg map[string]any, result any) {
	if err := conn.WriteJSON(map[string]any{"id": msg["id"], "type": "result", "success": true, "result": result}); err != nil {
		panic(err)
	}
}

// jsonOutput parses the JSON envelope a command printed through executeAppTest.
func jsonOutput(t *testing.T, out string) map[string]any {
	t.Helper()
	var envelope map[string]any
	if err := json.Unmarshal([]byte(out), &envelope); err != nil {
		t.Fatalf("output is not the JSON envelope: %s (%v)", out, err)
	}
	return envelope
}
