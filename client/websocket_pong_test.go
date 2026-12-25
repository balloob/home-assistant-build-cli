package client

import (
	"context"
	"testing"

	"github.com/gorilla/websocket"
)

// Home Assistant answers ping with a pong that has no success field.
func TestSendCommandAcceptsPong(t *testing.T) {
	server := contextTestServer(t, func(conn *websocket.Conn) error {
		if err := testAuthenticate(conn); err != nil {
			return err
		}
		var request map[string]any
		if err := conn.ReadJSON(&request); err != nil {
			return err
		}
		return conn.WriteJSON(map[string]any{"id": request["id"], "type": "pong"})
	})
	client := NewWebSocketClient(server.URL, "test")
	if err := client.Connect(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	}()
	if result, err := client.SendCommandContext(context.Background(), "ping", nil); err != nil || result != nil {
		t.Fatalf("pong: %v %v", result, err)
	}
}
