package cmd

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/home-assistant/hab/auth"
	"github.com/home-assistant/hab/client"
)

// restartServer is a Home Assistant that answers the restart call with status.
// Unless it refused (500), it then closes the open connections, is unreachable
// for one attempt, and reports states in turn, repeating the last one.
type restartServer struct {
	restarts, states atomic.Int32
}

func newRestartServer(t *testing.T, status int, states ...string) *restartServer {
	t.Helper()
	ha := &restartServer{}
	stop := make(chan struct{})
	var down atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/services/homeassistant/restart" {
			if ha.restarts.Add(1) == 1 && status != http.StatusInternalServerError {
				down.Store(true)
				close(stop)
			}
			w.WriteHeader(status)
			return
		}
		if down.CompareAndSwap(true, false) {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = conn.Close() }()
		var message map[string]any
		_ = conn.WriteJSON(map[string]any{"type": "auth_required"})
		_ = conn.ReadJSON(&message)
		_ = conn.WriteJSON(map[string]any{"type": "auth_ok"})

		commands := make(chan map[string]any)
		go func() {
			defer close(commands)
			for {
				var command map[string]any
				if conn.ReadJSON(&command) != nil {
					return
				}
				commands <- command
			}
		}()
		restarted := stop
		if ha.restarts.Load() > 0 {
			restarted = nil // This connection is to the new instance.
		}
		for {
			select {
			case <-restarted:
				return
			case command, open := <-commands:
				if !open {
					return
				}
				state := states[min(int(ha.states.Add(1))-1, len(states)-1)]
				_ = conn.WriteJSON(map[string]any{"id": command["id"], "type": "result", "success": true, "result": map[string]any{"state": state}})
			}
		}
	}))
	t.Cleanup(server.Close)
	t.Setenv("HAB_URL", server.URL)
	t.Setenv("HAB_TOKEN", "restart-test-token")
	previousManager, previousPoll := getAuthManager(), restartPollInterval
	cachedAuthMgr = auth.NewManager(t.TempDir())
	restartPollInterval = 10 * time.Millisecond
	restartForce = true
	t.Cleanup(func() {
		cachedAuthMgr, restartPollInterval = previousManager, previousPoll
		restartForce, restartNoWait, restartTimeout = false, false, 5*time.Minute
	})
	systemRestartCmd.SetContext(context.Background())
	return ha
}

func TestRestartWaitsForTheNewInstance(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusBadGateway} {
		ha := newRestartServer(t, status, "NOT_RUNNING", "STARTING", "RUNNING")
		if err := runSystemRestart(systemRestartCmd, nil); err != nil {
			t.Fatalf("status %d: %v", status, err)
		}
		if ha.restarts.Load() != 1 || ha.states.Load() != 3 {
			t.Fatalf("status %d: %d restarts, %d state checks", status, ha.restarts.Load(), ha.states.Load())
		}
	}
}

func TestRestartNoWait(t *testing.T) {
	ha := newRestartServer(t, http.StatusBadGateway, "RUNNING")
	restartNoWait = true
	if err := runSystemRestart(systemRestartCmd, nil); err != nil {
		t.Fatal(err)
	}
	if ha.restarts.Load() != 1 || ha.states.Load() != 0 {
		t.Fatalf("%d restarts, %d state checks", ha.restarts.Load(), ha.states.Load())
	}
}

func TestRestartRefused(t *testing.T) {
	ha := newRestartServer(t, http.StatusInternalServerError, "RUNNING")
	var apiErr *client.APIError
	if err := runSystemRestart(systemRestartCmd, nil); !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusInternalServerError {
		t.Fatalf("got %v", err)
	}
	if ha.restarts.Load() != 1 {
		t.Fatalf("%d restarts", ha.restarts.Load())
	}
}

func TestRestartUnconfirmed(t *testing.T) {
	ha := newRestartServer(t, http.StatusOK, "STARTING")
	restartTimeout = 300 * time.Millisecond
	var apiErr *client.APIError
	if err := runSystemRestart(systemRestartCmd, nil); !errors.As(err, &apiErr) || apiErr.Code != client.ErrCodeTimeout {
		t.Fatalf("got %v", err)
	}
	if apiErr.Retryable || ha.restarts.Load() != 1 {
		t.Fatalf("retryable %v, %d restarts", apiErr.Retryable, ha.restarts.Load())
	}
}
