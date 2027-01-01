package cmd

import (
	"net/http"
	"testing"
	"time"

	"github.com/home-assistant/hab/client"
)

func TestActionCallTimeout(t *testing.T) {
	fakeHA(t, nil, func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"service_response":{"answer":"yes"}}`))
	})
	t.Cleanup(func() { actionCallTimeout, actionCallReturnResponse = client.DefaultTimeout, false })

	for timeout, want := range map[string]string{"50ms": client.ErrCodeTimeout, "10s": "", "0s": client.ErrCodeInputError} {
		_, err := executeRoot(t, "action", "call", "conversation.process", "-r", "--timeout", timeout)
		code := ""
		if err != nil {
			code, _, _ = classifyError(err)
		}
		if code != want {
			t.Errorf("--timeout %s: code %q, want %q: %v", timeout, code, want, err)
		}
	}
}
