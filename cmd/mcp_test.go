package cmd

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/home-assistant/hab/auth"
	"github.com/home-assistant/hab/client"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type mcpRequest struct {
	path, method, name string
	header             http.Header
	params             map[string]any
}

type mcpFake struct {
	mu       sync.Mutex
	requests []mcpRequest
}

// calls returns the tools/call requests the server received.
func (f *mcpFake) calls() []mcpRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(f.requests), func(r mcpRequest) bool { return r.method != "tools/call" })
}

// mcpTestServer offers one tool per side effect on two pages, and answers a
// call with what answer writes.
func mcpTestServer(t *testing.T, answer http.HandlerFunc) *mcpFake {
	t.Helper()
	fake := &mcpFake{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var message struct {
			Method string
			Params map[string]any
		}
		decoder := json.NewDecoder(r.Body)
		decoder.UseNumber()
		if err := decoder.Decode(&message); err != nil {
			t.Error(err)
		}
		fake.mu.Lock()
		name, _ := message.Params["name"].(string)
		fake.requests = append(fake.requests, mcpRequest{r.URL.Path, message.Method, name, r.Header, message.Params})
		fake.mu.Unlock()
		if message.Method == "tools/call" {
			answer(w, r)
			return
		}
		if _, ok := message.Params["cursor"]; !ok {
			// An empty string is a valid cursor: there is another page.
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"nextCursor":"","tools":[
				{"name":"demo__wipe","description":"Delete everything. It cannot be undone.","inputSchema":{"type":"object"}}]}}`))
			return
		}
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"tools":[
			{"name":"demo__set","description":"Change a setting.","inputSchema":{"type":"object"},"annotations":{"destructiveHint":false}},
			{"name":"demo__read","description":"Read the sidebar.\nMore detail.","inputSchema":{"type":"object","required":["id"]},"annotations":{"readOnlyHint":true,"destructiveHint":false}}]}}`))
	}))
	t.Cleanup(server.Close)
	t.Setenv("HAB_URL", server.URL)
	t.Setenv("HAB_TOKEN", "mcp-test-token")
	previous := getAuthManager()
	cachedAuthMgr = auth.NewManager(t.TempDir())
	t.Cleanup(func() { cachedAuthMgr = previous })
	return fake
}

func mcpAnswer(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }
}

func decodeMCPData(t *testing.T, out string) any {
	t.Helper()
	var response struct{ Data any }
	decoder := json.NewDecoder(strings.NewReader(out))
	decoder.UseNumber()
	if err := decoder.Decode(&response); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return response.Data
}

func TestMCPListAndGet(t *testing.T) {
	fake := mcpTestServer(t, nil)
	out, err := executeAppTest(t, newMCPListCommand())
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(decodeMCPData(t, out))
	want := `[{"description":"Read the sidebar.","name":"demo__read","side_effect":"read"},` +
		`{"description":"Change a setting.","name":"demo__set","side_effect":"write"},` +
		`{"description":"Delete everything.","name":"demo__wipe","side_effect":"destructive"}]`
	if string(got) != want {
		t.Fatalf("list: %s", got)
	}

	request := fake.requests[0]
	meta, _ := request.params["_meta"].(map[string]any)
	if request.path != "/api/mcp" || request.header.Get("Authorization") != "Bearer mcp-test-token" ||
		request.header.Get("Mcp-Method") != "tools/list" || request.header.Get("MCP-Protocol-Version") != "2026-07-28" ||
		meta["io.modelcontextprotocol/protocolVersion"] != "2026-07-28" || meta["io.modelcontextprotocol/clientCapabilities"] == nil {
		t.Fatalf("request: %s %v %v", request.path, request.header, request.params)
	}

	out, err = executeAppTest(t, newMCPListCommand(), "--search", "SIDEBAR read", "--brief", "--api", "assist")
	if err != nil {
		t.Fatal(err)
	}
	got, _ = json.Marshal(decodeMCPData(t, out))
	if string(got) != `[{"name":"demo__read","side_effect":"read"}]` {
		t.Fatalf("search: %s", got)
	}
	if last := fake.requests[len(fake.requests)-1]; last.path != "/api/mcp/assist" {
		t.Fatalf("--api path: %s", last.path)
	}

	out, err = executeAppTest(t, newMCPGetCommand(), "demo__read")
	if err != nil {
		t.Fatal(err)
	}
	tool, _ := decodeMCPData(t, out).(map[string]any)
	schema, _ := json.Marshal(tool["input_schema"])
	if tool["description"] != "Read the sidebar.\nMore detail." || string(schema) != `{"required":["id"],"type":"object"}` {
		t.Fatalf("get: %s", out)
	}

	_, err = executeAppTest(t, newMCPGetCommand(), "nope")
	if code, _, _ := classifyError(err); code != client.ErrCodeNotFound {
		t.Fatalf("unknown tool: %v", err)
	}
}

func TestMCPCallConfirmsOnlyDestructiveTools(t *testing.T) {
	previous := stdinIsTerminalFunc
	stdinIsTerminalFunc = func() bool { return false }
	t.Cleanup(func() { stdinIsTerminalFunc = previous })
	answer := mcpAnswer(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"{\"big\":9007199254740993}"}]}}`)

	for _, tc := range []struct {
		name  string
		args  []string
		code  string
		calls int
	}{
		{"read", []string{"demo__read"}, "", 1},
		{"write", []string{"demo__set"}, "", 1},
		{"destructive", []string{"demo__wipe"}, client.ErrCodeConfirmationRequired, 0},
		{"forced", []string{"demo__wipe", "--force"}, "", 1},
		{"plan", []string{"demo__wipe", "--force", "--plan", "--data", `{"secret":"private value"}`}, "", 0},
		{"bad arguments", []string{"demo__read", "--data", `[1]`}, client.ErrCodeInputError, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := mcpTestServer(t, answer)
			out, err := executeAppTest(t, newMCPCallCommand(), tc.args...)
			code := ""
			if err != nil {
				code, _, _ = classifyError(err)
			}
			if code != tc.code || len(fake.calls()) != tc.calls {
				t.Fatalf("code %q, %d calls: %v", code, len(fake.calls()), err)
			}
			if strings.Contains(out, "private value") {
				t.Fatalf("plan shows arguments: %s", out)
			}
		})
	}

	fake := mcpTestServer(t, answer)
	out, err := executeAppTest(t, newMCPCallCommand(), "demo__read", "--data", `{"id":9007199254740993}`)
	if err != nil {
		t.Fatal(err)
	}
	call := fake.calls()[0]
	arguments, _ := call.params["arguments"].(map[string]any)
	if call.name != "demo__read" || call.header.Get("Mcp-Name") != "demo__read" || arguments["id"] != json.Number("9007199254740993") {
		t.Fatalf("call: %v %v", call.header, call.params)
	}
	if data, _ := decodeMCPData(t, out).(map[string]any); data["big"] != json.Number("9007199254740993") {
		t.Fatalf("output: %s", out)
	}
}

func TestMCPCallFailures(t *testing.T) {
	slow := func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	gateway := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }
	for _, tc := range []struct {
		name, tool, code, category, message string
		answer                              http.HandlerFunc
	}{
		{"tool error", "demo__read", client.ErrCodeAPIError, "api", "nope",
			mcpAnswer(`{"jsonrpc":"2.0","id":1,"result":{"isError":true,"content":[{"type":"text","text":"Error calling tool: nope"}]}}`)},
		{"protocol error", "demo__read", client.ErrCodeAPIError, "api", "nope",
			mcpAnswer(`{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"nope"}}`)},
		{"unfinished result", "demo__read", client.ErrCodeAPIError, "api", "input_required",
			mcpAnswer(`{"jsonrpc":"2.0","id":1,"result":{"resultType":"input_required"}}`)},
		{"malformed result", "demo__read", client.ErrCodeAPIError, "api", "unexpected result",
			mcpAnswer(`{"jsonrpc":"2.0","id":1,"result":"yes"}`)},
		{"read timeout", "demo__read", client.ErrCodeTimeout, "timeout", "", slow},
		{"write timeout", "demo__set", client.ErrCodeTimeout, "unknown_outcome", "", slow},
		{"write behind a failing gateway", "demo__set", client.ErrCodeConnectionError, "unknown_outcome", "", gateway},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mcpTestServer(t, tc.answer)
			_, err := executeAppTest(t, newMCPCallCommand(), tc.tool, "--timeout", "500ms")
			code, message, details := classifyError(err)
			if code != tc.code || details["category"] != tc.category {
				t.Fatalf("%s %v: %v", code, details, err)
			}
			if !strings.Contains(message, tc.message) {
				t.Fatalf("message: %s", message)
			}
		})
	}
}

func TestMCPToolSetFlag(t *testing.T) {
	fake := mcpTestServer(t, mcpAnswer(`{"jsonrpc":"2.0","id":1,"result":{"isError":true,"content":[{"type":"text","text":"nope"}]}}`))
	for tool, want := range map[string]string{
		"demo__read": "hab mcp get demo__read --json --api assist",
		"nope":       "hab mcp list --search <words> --json --api assist",
	} {
		_, err := executeAppTest(t, newMCPCallCommand(), tool, "--api", "assist")
		var apiErr *client.APIError
		if !errors.As(err, &apiErr) || !slices.Equal(apiErr.SuggestedCommands, []string{want}) {
			t.Fatalf("%s: %v", tool, err)
		}
	}

	requests := len(fake.requests)
	_, err := executeAppTest(t, newMCPListCommand(), "--api", "../states")
	if code, _, _ := classifyError(err); code != client.ErrCodeInputError || len(fake.requests) != requests {
		t.Fatalf("bad --api: %v", err)
	}
}

func TestMCPTextOutput(t *testing.T) {
	mcpTestServer(t, mcpAnswer(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"done"}]}}`))
	for _, tc := range []struct {
		command *cobra.Command
		args    []string
		want    string
	}{
		{newMCPListCommand(), nil, "demo__read (read): Read the sidebar.\n"},
		{newMCPGetCommand(), []string{"demo__read"}, `"name": "demo__read"`},
		{newMCPCallCommand(), []string{"demo__read"}, "done\n"},
	} {
		// executeAppTest asks for JSON; PreRun runs after that.
		tc.command.PreRun = func(*cobra.Command, []string) { viper.Set("text", true) }
		out, err := executeAppTest(t, tc.command, tc.args...)
		if err != nil || !strings.Contains(out, tc.want) {
			t.Fatalf("%s: %v %q", tc.command.Name(), err, out)
		}
	}
}

func TestMCPHTTPErrors(t *testing.T) {
	for status, code := range map[int]string{
		http.StatusUnauthorized: client.ErrCodeAuthenticationError,
		http.StatusForbidden:    client.ErrCodePermissionDenied,
		http.StatusNotFound:     client.ErrCodeNotFound,
	} {
		mcpTestServer(t, nil)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
		defer server.Close()
		t.Setenv("HAB_URL", server.URL)
		_, err := executeAppTest(t, newMCPListCommand())
		var apiErr *client.APIError
		if !errors.As(err, &apiErr) || apiErr.Code != code || apiErr.StatusCode != status {
			t.Fatalf("%d: %v", status, err)
		}
	}
}
