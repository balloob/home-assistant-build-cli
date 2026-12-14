package client

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

type scriptReadFunc func(context.Context, string, map[string]any) (any, error)

func (f scriptReadFunc) SendCommandContext(ctx context.Context, command string, params map[string]any) (any, error) {
	return f(ctx, command, params)
}

func TestWaitForScriptConfig(t *testing.T) {
	want := map[string]any{"sequence": []any{map[string]any{"delay": 2}}}
	stale := map[string]any{"config": map[string]any{"sequence": []any{}}}
	loaded := map[string]any{"config": map[string]any{"sequence": []any{map[string]any{"delay": json.Number("2")}}}}
	for _, tc := range []struct {
		name     string
		replies  []any
		verified bool
	}{
		{"reload in progress", []any{stale, &APIError{Code: "not_found"}, loaded}, true},
		{"unsupported", []any{&APIError{Code: "unknown_command"}}, false},
		{"malformed", []any{map[string]any{}}, false},
		{"cancelled while stale", []any{stale}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			calls := 0
			read := scriptReadFunc(func(ctx context.Context, command string, params map[string]any) (any, error) {
				if command != "script/config" || params["entity_id"] != "script.x" || calls >= len(tc.replies) {
					t.Fatalf("unexpected call %d: %s %v", calls, command, params)
				}
				reply := tc.replies[calls]
				calls++
				if err, ok := reply.(error); ok {
					return nil, err
				}
				if calls == len(tc.replies) && !tc.verified {
					cancel()
				}
				return reply, nil
			})
			if got := WaitForScriptConfig(ctx, read, "script.x", want); got != tc.verified || calls != len(tc.replies) {
				t.Fatalf("verified = %v after %d reads", got, calls)
			}
		})
	}
}
