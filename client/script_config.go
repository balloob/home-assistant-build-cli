package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"
)

type scriptConfigReader interface {
	SendCommandContext(context.Context, string, map[string]any) (any, error)
}

// WaitForScriptConfig checks the loaded entity, not the editor's stored YAML.
// An entity can disappear briefly while Home Assistant replaces it.
func WaitForScriptConfig(ctx context.Context, ws scriptConfigReader, entityID string, config any) bool {
	want, err := json.Marshal(config)
	if err != nil {
		return false
	}
	params := map[string]any{"entity_id": entityID}
	for ctx.Err() == nil {
		result, err := ws.SendCommandContext(ctx, "script/config", params)
		if err != nil {
			var apiErr *APIError
			if !errors.As(err, &apiErr) || apiErr.Code != "not_found" {
				return false
			}
		} else {
			response, _ := result.(map[string]any)
			loaded, ok := response["config"].(map[string]any)
			if !ok {
				return false
			}
			got, err := json.Marshal(loaded)
			if err != nil {
				return false
			}
			if bytes.Equal(got, want) {
				return true
			}
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(100 * time.Millisecond):
		}
	}
	return false
}
