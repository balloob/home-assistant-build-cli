package cmd

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/home-assistant/hab/client"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

func TestWSCallSendsPayloadAndPrintsResultExactly(t *testing.T) {
	result := map[string]any{
		"big":  json.Number("9007199254740993"),
		"deep": []any{map[string]any{"url": "rtsp://camera/a?b=1&c=<2>", "long": strings.Repeat("x", 80)}},
	}
	for _, textMode := range []bool{false, true} {
		requests, _ := appTestServer(t, result, nil)
		cmd := newWSCallCommand()
		// executeAppTest forces JSON mode, so select the mode once the command runs.
		cmd.PreRun = func(*cobra.Command, []string) { viper.Set("text", textMode) }
		out, err := executeAppTest(t, cmd, "camera/capabilities", "--data", `{"entity_id":"camera.front","big":9007199254740993}`)
		if err != nil {
			t.Fatal(err)
		}
		request := <-requests
		if request["type"] != "camera/capabilities" || request["entity_id"] != "camera.front" || request["big"] != json.Number("9007199254740993") {
			t.Fatalf("request: %#v", request)
		}
		var printed any
		decoder := json.NewDecoder(strings.NewReader(out))
		decoder.UseNumber()
		if err := decoder.Decode(&printed); err != nil {
			t.Fatalf("textMode=%v: %v: %s", textMode, err, out)
		}
		if !textMode {
			printed = printed.(map[string]any)["data"]
		}
		got, _ := json.Marshal(printed)
		want, _ := json.Marshal(result)
		if string(got) != string(want) {
			t.Fatalf("textMode=%v: got %s want %s", textMode, got, want)
		}
		if textMode && !strings.Contains(out, "a?b=1&c=<2>") {
			t.Fatalf("text output escaped the result: %s", out)
		}
	}
}

func TestWSCallRejectsAndPreviewsWithoutConnecting(t *testing.T) {
	for _, data := range []string{`{"type":"other"}`, `{"id":3}`, `[1]`, `null`} {
		_, connections := appTestServer(t, nil, nil)
		_, err := executeAppTest(t, newWSCallCommand(), "get_config", "--data", data)
		if code, _, _ := classifyError(err); err == nil || code != client.ErrCodeInputError {
			t.Fatalf("%s: %v", data, err)
		}
		if connections.Load() != 0 {
			t.Fatalf("%s reached the server", data)
		}
	}

	_, connections := appTestServer(t, nil, nil)
	out, err := executeAppTest(t, newWSCallCommand(), "config/area_registry/create", "--data", `{"name":"private value"}`, "--plan")
	if err != nil {
		t.Fatal(err)
	}
	if connections.Load() != 0 || strings.Contains(out, "private value") || !strings.Contains(out, "config/area_registry/create") {
		t.Fatalf("plan: %d connections: %s", connections.Load(), out)
	}
}

func TestWSCallTimeoutIsUnknownOutcome(t *testing.T) {
	requests, _ := appTestServer(t, noReply{}, nil)
	start := time.Now()
	_, err := executeAppTest(t, newWSCallCommand(), "config/area_registry/delete", "--data", `{"area_id":"kitchen"}`, "--timeout", "100ms")
	code, _, details := classifyError(err)
	if code != client.ErrCodeTimeout || details["category"] != "unknown_outcome" || details["retryable"] != false {
		t.Fatalf("lost command: %s, %v, %v", code, details, err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("--timeout was ignored: waited %s", elapsed)
	}
	<-requests // The command was sent before the timeout.
}

func TestWSCallReturnsServerError(t *testing.T) {
	appTestServer(t, nil, map[string]any{"code": "unknown_command", "message": "Unknown command."})
	_, err := executeAppTest(t, newWSCallCommand(), "nope")
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "unknown_command" || apiErr.Message != "Unknown command." {
		t.Fatalf("error: %#v", err)
	}
}
