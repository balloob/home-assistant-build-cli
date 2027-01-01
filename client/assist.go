package client

import (
	"context"
	"time"

	"github.com/gorilla/websocket"
)

// RunAssistPipeline runs an Assist pipeline and returns its events, also those
// received before an error. params are the fields of assist_pipeline/run. audio
// holds raw samples, which are sent in chunks of chunkSize bytes when Home
// Assistant is ready for them. Closing the connection cancels a run.
func (c *WebSocketClient) RunAssistPipeline(ctx context.Context, params map[string]any, audio []byte, chunkSize int) ([]map[string]any, error) {
	incoming := make(chan map[string]any, 64)
	_, unsubscribe, err := c.subscribe(ctx, "assist_pipeline/run", params, func(event map[string]any) {
		select {
		case incoming <- event:
		case <-ctx.Done():
		}
	})
	if err != nil {
		return nil, err
	}
	defer unsubscribe()

	var events []map[string]any
	for {
		var event map[string]any
		select {
		case <-ctx.Done():
			return events, ctx.Err()
		case event = <-incoming:
		case <-c.disconnected:
			// Events that arrived before the connection closed still count.
			select {
			case event = <-incoming:
			default:
				return events, &APIError{Code: ErrCodeConnectionError, Message: "connection closed during the pipeline run", Category: "connection", Transport: "websocket"}
			}
		}
		events = append(events, event)
		switch event["type"] {
		case "run-start":
			if audio == nil {
				continue
			}
			if err := c.sendAssistAudio(ctx, event, audio, chunkSize); err != nil {
				return events, err
			}
		case "run-end":
			return events, nil
		}
	}
}

// sendAssistAudio sends the samples as binary messages. Each starts with the
// handler ID from the run-start event, and one with only that ID ends the audio.
func (c *WebSocketClient) sendAssistAudio(ctx context.Context, runStart map[string]any, audio []byte, chunkSize int) error {
	data, _ := runStart["data"].(map[string]any)
	runner, _ := data["runner_data"].(map[string]any)
	handler, ok := runner["stt_binary_handler_id"].(float64)
	if !ok {
		return &APIError{Code: ErrCodeAPIError, Message: "Home Assistant did not say where to send the audio", Transport: "websocket"}
	}
	for start := 0; ; start += chunkSize {
		chunk := audio[min(start, len(audio)):min(start+chunkSize, len(audio))]
		if err := c.sendBinary(ctx, append([]byte{byte(handler)}, chunk...)); err != nil {
			return err
		}
		if len(chunk) == 0 {
			return nil
		}
	}
}

func (c *WebSocketClient) sendBinary(ctx context.Context, message []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	deadline, _ := ctx.Deadline()
	err := c.conn.SetWriteDeadline(deadline)
	if err == nil {
		err = c.conn.WriteMessage(websocket.BinaryMessage, message)
	}
	if resetErr := c.conn.SetWriteDeadline(time.Time{}); err == nil {
		err = resetErr
	}
	if err != nil {
		return &APIError{Code: ErrCodeConnectionError, Message: "failed to send audio: " + err.Error(), Category: "connection", Transport: "websocket"}
	}
	return nil
}
