package cmd

import (
	"bytes"
	"encoding/binary"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/home-assistant/hab/client"
)

func testWAV(channels, bits uint16, samples []byte) []byte {
	var b bytes.Buffer
	b.WriteString("RIFF\x00\x00\x00\x00WAVELIST\x03\x00\x00\x00abc\x00fmt \x10\x00\x00\x00")
	for _, value := range []any{uint16(1), channels, uint32(16000), uint32(32000), uint16(2), bits} {
		_ = binary.Write(&b, binary.LittleEndian, value)
	}
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, uint32(len(samples)))
	b.Write(samples)
	return b.Bytes()
}

// assistFakeHA runs pipelines: it collects the audio that a run sends and
// answers with the given events between run-start and run-end.
func assistFakeHA(t *testing.T, events ...map[string]any) (request *map[string]any, audio *[]byte) {
	t.Helper()
	request, audio = &map[string]any{}, &[]byte{}
	fakeHA(t, func(conn *websocket.Conn, msg map[string]any) {
		if msg["type"] != "assist_pipeline/run" {
			wsResult(conn, msg, nil)
			return
		}
		*request = msg
		wsResult(conn, msg, nil)
		send := func(event map[string]any) {
			_ = conn.WriteJSON(map[string]any{"id": msg["id"], "type": "event", "event": event})
		}
		send(map[string]any{"type": "run-start", "data": map[string]any{"runner_data": map[string]any{"stt_binary_handler_id": 7}}})
		for msg["start_stage"] == "stt" {
			kind, data, err := conn.ReadMessage()
			if err != nil || kind != websocket.BinaryMessage || data[0] != 7 {
				t.Errorf("audio message: %v, type %d, % x", err, kind, data)
				return
			}
			if len(data) == 1 {
				break
			}
			*audio = append(*audio, data[1:]...)
		}
		for _, event := range events {
			if event == nil { // drop the connection
				_ = conn.Close()
				return
			}
			send(event)
		}
		send(map[string]any{"type": "run-end"})
	}, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tts_proxy/answer.mp3" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("spoken answer"))
	})
	return request, audio
}

func TestAssistRun(t *testing.T) {
	request, audio := assistFakeHA(t,
		map[string]any{"type": "intent-end", "data": map[string]any{}},
		map[string]any{"type": "tts-end", "data": map[string]any{"tts_output": map[string]any{"url": "/api/tts_proxy/answer.mp3"}}})
	eventTypes := func(out string) (types []string) {
		for _, event := range jsonOutput(t, out)["data"].(map[string]any)["events"].([]any) {
			types = append(types, event.(map[string]any)["type"].(string))
		}
		return types
	}

	out, err := executeAppTest(t, newAssistRunCommand(), "--sentence", "hello")
	if err != nil {
		t.Fatal(err)
	}
	if got := eventTypes(out); !slices.Equal(got, []string{"run-start", "intent-end", "tts-end", "run-end"}) {
		t.Fatalf("events: %v", got)
	}
	if r := *request; r["start_stage"] != "intent" || r["end_stage"] != "intent" || r["pipeline"] != nil || r["input"].(map[string]any)["text"] != "hello" {
		t.Fatalf("text request: %v", r)
	}

	dir := t.TempDir()
	samples := bytes.Repeat([]byte{1, 2, 3, 4}, 2000) // more than two chunks
	wav, reply := filepath.Join(dir, "command.wav"), filepath.Join(dir, "reply.mp3")
	if err := os.WriteFile(wav, testWAV(1, 16, samples), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = executeAppTest(t, newAssistRunCommand(), "kitchen", "--audio", wav, "--output", reply); err != nil {
		t.Fatal(err)
	}
	if r := *request; r["start_stage"] != "stt" || r["end_stage"] != "tts" || r["pipeline"] != "kitchen" || r["input"].(map[string]any)["sample_rate"] != float64(16000) {
		t.Fatalf("audio request: %v", r)
	}
	if !bytes.Equal(*audio, samples) {
		t.Fatalf("sent %d bytes of audio, want %d", len(*audio), len(samples))
	}
	if saved, err := os.ReadFile(reply); err != nil || string(saved) != "spoken answer" {
		t.Fatalf("saved answer: %q, %v", saved, err)
	}

	// The file exists now, so the next run must not start.
	*request = nil
	if _, err = executeAppTest(t, newAssistRunCommand(), "--sentence", "hello", "--output", reply); err == nil || *request != nil {
		t.Fatalf("existing output: %v, request %v", err, *request)
	}
}

func TestAssistRunFailures(t *testing.T) {
	for _, tc := range []struct {
		name, code, category string
		event                map[string]any
	}{
		{"pipeline error", "stt-no-text-recognized", "api", map[string]any{"type": "error", "data": map[string]any{"code": "stt-no-text-recognized", "message": "No text recognized"}}},
		{"lost connection", client.ErrCodeConnectionError, "unknown_outcome", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assistFakeHA(t, tc.event)
			_, err := executeAppTest(t, newAssistRunCommand(), "--sentence", "hello")
			code, _, details := classifyError(err)
			if events, _ := details["events"].([]map[string]any); code != tc.code || details["category"] != tc.category || len(events) == 0 {
				t.Fatalf("%s %v: %v", code, details, err)
			}
		})
	}
}

func TestAssistRunGuardrailsDoNotConnect(t *testing.T) {
	_, connections := appTestServer(t, nil, nil)
	stereo := filepath.Join(t.TempDir(), "stereo.wav")
	if err := os.WriteFile(stereo, testWAV(2, 16, []byte{1, 2, 3, 4}), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{},
		{"--sentence", "a", "--audio", stereo},
		{"--audio", stereo},
		{"--audio", "missing.wav"},
		{"--sentence", "a", "--timeout", "0s"},
	} {
		if _, err := executeAppTest(t, newAssistRunCommand(), args...); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
	out, err := executeAppTest(t, newAssistRunCommand(), "--sentence", "a", "--plan")
	if err != nil || !strings.Contains(out, `"would_change": true`) {
		t.Fatalf("plan: %s, %v", out, err)
	}
	if connections.Load() != 0 {
		t.Fatal("rejected input or a plan connected to Home Assistant")
	}
}

func TestParseSpeechWAV(t *testing.T) {
	rate, samples, err := parseSpeechWAV(testWAV(1, 16, []byte{1, 2, 3, 4}))
	if err != nil || rate != 16000 || !bytes.Equal(samples, []byte{1, 2, 3, 4}) {
		t.Fatalf("%d % x %v", rate, samples, err)
	}
	// ffmpeg writes the maximum size when its output is a pipe.
	piped := testWAV(1, 16, []byte{1, 2})
	binary.LittleEndian.PutUint32(piped[len(piped)-6:], 0xFFFFFFFF)
	if _, samples, err = parseSpeechWAV(piped); err != nil || !bytes.Equal(samples, []byte{1, 2}) {
		t.Fatalf("piped: % x %v", samples, err)
	}
	for name, data := range map[string][]byte{"not WAV": []byte("ID3"), "8 bit": testWAV(1, 8, []byte{1, 2}), "no audio": testWAV(1, 16, nil), "cut off": testWAV(1, 16, nil)[:30]} {
		if _, _, err := parseSpeechWAV(data); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
}
