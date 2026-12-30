package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// The MCP revision hab speaks. It has no handshake or session: every request
// is one POST. Home Assistant releases older than the revision answer it too,
// because they also serve each POST on its own and ignore the extra fields.
// https://modelcontextprotocol.io/specification/2026-07-28/basic
const mcpProtocolVersion = "2026-07-28"

// MCPClient calls the MCP server of Home Assistant's "Model Context Protocol
// Server" integration with the Home Assistant access token.
type MCPClient struct {
	BaseURL string
	Token   string
	API     string // LLM API ID; empty serves what the integration is set to expose
	Version string // hab's version, sent as clientInfo
}

// MCPTool is one tool as the server describes it.
type MCPTool struct {
	Name        string          `json:"name"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
	Annotations struct {
		ReadOnlyHint    bool  `json:"readOnlyHint"`
		DestructiveHint *bool `json:"destructiveHint"`
	} `json:"annotations"`
}

// SideEffect is "read", "write" or "destructive". A tool that does not say it
// is harmless counts as destructive, as the MCP specification defines.
func (t MCPTool) SideEffect() string {
	switch {
	case t.Annotations.ReadOnlyHint:
		return "read"
	case t.Annotations.DestructiveHint != nil && !*t.Annotations.DestructiveHint:
		return "write"
	}
	return "destructive"
}

// MCPResult is the result of a tool call.
type MCPResult struct {
	Content []map[string]any `json:"content"`
	IsError bool             `json:"isError"`
}

// Data returns what the tool answered. Home Assistant sends one text block
// holding JSON, which is parsed; other text stays a string, and any other
// content is returned as the server sent it.
func (r *MCPResult) Data() any {
	if len(r.Content) != 1 || r.Content[0]["type"] != "text" {
		return r.Content
	}
	text, _ := r.Content[0]["text"].(string)
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber() // keep large IDs exact
	var value any
	if decoder.Decode(&value) == nil && !decoder.More() {
		return value
	}
	return text
}

// ListTools returns every tool the server offers.
func (c *MCPClient) ListTools(ctx context.Context) ([]MCPTool, error) {
	var tools []MCPTool
	params := map[string]any{}
	for {
		var page struct {
			Tools      []MCPTool `json:"tools"`
			NextCursor *string   `json:"nextCursor"`
		}
		if err := c.request(ctx, "tools/list", "", params, &page); err != nil {
			return nil, err
		}
		tools = append(tools, page.Tools...)
		if page.NextCursor == nil { // an empty string is a valid cursor
			return tools, nil
		}
		params["cursor"] = *page.NextCursor
	}
}

// CallTool runs one tool. A tool that fails answers with IsError set, not
// with an error.
func (c *MCPClient) CallTool(ctx context.Context, name string, arguments map[string]any) (*MCPResult, error) {
	var result MCPResult
	params := map[string]any{"name": name, "arguments": arguments}
	if err := c.request(ctx, "tools/call", name, params, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *MCPClient) endpoint() string {
	endpoint := strings.TrimRight(c.BaseURL, "/") + "/api/mcp"
	if c.API != "" {
		endpoint += "/" + url.PathEscape(c.API)
	}
	return endpoint
}

// request sends one JSON-RPC request and decodes its result. name is the tool
// a request is about, which the protocol repeats in a header.
func (c *MCPClient) request(ctx context.Context, method, name string, params map[string]any, result any) error {
	params["_meta"] = map[string]any{
		"io.modelcontextprotocol/protocolVersion":    mcpProtocolVersion,
		"io.modelcontextprotocol/clientCapabilities": map[string]any{},
		"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "hab", "version": c.Version},
	}
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	// Home Assistant answers with plain JSON; hab reads no event streams.
	req.Header.Set("Accept", "application/json")
	req.Header.Set("MCP-Protocol-Version", mcpProtocolVersion)
	req.Header.Set("Mcp-Method", method)
	if name != "" {
		req.Header.Set("Mcp-Name", name)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return mcpTransportError(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return mcpTransportError(err)
	}

	var message struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	decodeErr := json.Unmarshal(data, &message)
	// A server may send a JSON-RPC error with a non-200 status.
	if decodeErr == nil && message.Error != nil {
		return &APIError{Code: ErrCodeAPIError, Message: "MCP server: " + message.Error.Message, Details: map[string]any{"rpc_code": message.Error.Code}, StatusCode: resp.StatusCode}
	}
	if resp.StatusCode != http.StatusOK {
		return c.statusError(resp.StatusCode, data)
	}
	if decodeErr != nil || message.Result == nil {
		return &APIError{Code: ErrCodeAPIError, Message: "the MCP server sent no JSON-RPC result"}
	}
	decoder := json.NewDecoder(bytes.NewReader(message.Result))
	decoder.UseNumber()
	return decoder.Decode(result)
}

func mcpTransportError(err error) error {
	code := ErrCodeConnectionError
	var netErr net.Error
	switch {
	case errors.Is(err, context.Canceled):
		code = ErrCodeCancelled
	case errors.As(err, &netErr) && netErr.Timeout():
		code = ErrCodeTimeout
	}
	return &APIError{Code: code, Message: fmt.Sprintf("MCP request failed: %s", err)}
}

func (c *MCPClient) statusError(status int, body []byte) error {
	text := strings.TrimSpace(string(body))
	if len(text) > 500 {
		text = strings.ToValidUTF8(text[:500], "") + "…"
	}
	apiErr := &APIError{Code: ErrCodeAPIError, Message: fmt.Sprintf("MCP server answered HTTP %d: %s", status, text), StatusCode: status}
	switch {
	case status == http.StatusUnauthorized:
		apiErr.Code = ErrCodeAuthenticationError
	case status == http.StatusForbidden:
		apiErr.Code = ErrCodePermissionDenied
		apiErr.SuggestedFix = "Use a Home Assistant administrator account, or --api assist, which any account can use."
	case status == http.StatusNotFound:
		apiErr.Code = ErrCodeNotFound
		if c.API != "" {
			apiErr.SuggestedFix = "Check the --api ID and that the 'Model Context Protocol Server' integration is set up."
		} else {
			apiErr.SuggestedFix = "Add the 'Model Context Protocol Server' integration in Home Assistant."
			apiErr.SuggestedCommands = []string{"hab integration flow start mcp_server --json"}
		}
	case isGatewayStatus(status):
		// The request may have reached Home Assistant, so this is not a plain refusal.
		apiErr.Code = ErrCodeConnectionError
	}
	return apiErr
}
