package client

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/home-assistant/hab/input"
	log "github.com/sirupsen/logrus"
)

// The MCP revision hab speaks, as far as Home Assistant needs it. It has no
// handshake or session: every request is one POST. Home Assistant releases older
// than the revision answer it too, because they also serve each POST on its own
// and ignore the extra fields.
// https://modelcontextprotocol.io/specification/2026-07-28/basic
const mcpProtocolVersion = "2026-07-28"

// Following a redirect would turn the POST into a GET or send a tool call
// again, and could carry the token to plain HTTP.
var mcpHTTPClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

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
	Content    []map[string]any `json:"content"`
	IsError    bool             `json:"isError"`
	ResultType string           `json:"resultType"`
}

// Data returns what the tool answered. Home Assistant sends one text block
// holding JSON, which is parsed; other text stays a string, and any other
// content is returned as the server sent it.
func (r *MCPResult) Data() any {
	if len(r.Content) != 1 || r.Content[0]["type"] != "text" {
		return r.Content
	}
	text, _ := r.Content[0]["text"].(string)
	var value any
	if input.DecodeJSONExact([]byte(text), &value) == nil { // keeps large IDs exact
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
		// Listing changes nothing, so it is asked again while a proxy answers
		// for a Home Assistant that is down.
		err := retryGateway(ctx, func() (int, error) {
			return c.request(ctx, "tools/list", "", params, &page)
		})
		if err != nil {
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
	if _, err := c.request(ctx, "tools/call", name, params, &result); err != nil {
		return nil, err
	}
	// Any other type means the tool has not run to the end.
	if result.ResultType != "" && result.ResultType != "complete" {
		return nil, &APIError{Code: ErrCodeAPIError, Message: fmt.Sprintf("the MCP server answered with a %q result, which hab does not support", result.ResultType)}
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
// a request is about, which the protocol repeats in a header. status is the
// HTTP status, or 0 if the server did not answer.
func (c *MCPClient) request(ctx context.Context, method, name string, params map[string]any, result any) (status int, err error) {
	params["_meta"] = map[string]any{
		"io.modelcontextprotocol/protocolVersion":    mcpProtocolVersion,
		"io.modelcontextprotocol/clientCapabilities": map[string]any{},
		"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "hab", "version": c.Version},
	}
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint(), bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	// Home Assistant answers with plain JSON; hab reads no event streams.
	req.Header.Set("Accept", "application/json")
	req.Header.Set("MCP-Protocol-Version", mcpProtocolVersion)
	req.Header.Set("Mcp-Method", method)
	if name != "" {
		req.Header.Set("Mcp-Name", mcpHeaderValue(name))
	}

	log.WithFields(log.Fields{"method": method, "url": c.endpoint()}).Debug("MCP request")
	// Transport errors stay wrapped, so they are classified like any request's.
	resp, err := mcpHTTPClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("MCP request failed: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, fmt.Errorf("MCP request failed: %w", err)
	}
	log.WithFields(log.Fields{"status": resp.StatusCode, "bodyLength": len(data)}).Debug("MCP response")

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
		return resp.StatusCode, &APIError{Code: ErrCodeAPIError, Message: "MCP server: " + message.Error.Message, Details: map[string]any{"rpc_code": message.Error.Code}, StatusCode: resp.StatusCode}
	}
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, c.statusError(resp, data)
	}
	if decodeErr != nil || message.Result == nil {
		return resp.StatusCode, &APIError{Code: ErrCodeAPIError, Message: "the MCP server sent no JSON-RPC result"}
	}
	if err := input.DecodeJSONExact(message.Result, result); err != nil {
		return resp.StatusCode, &APIError{Code: ErrCodeAPIError, Message: fmt.Sprintf("the MCP server sent an unexpected result: %s", err)}
	}
	return resp.StatusCode, nil
}

// mcpHeaderValue encodes a tool name that an HTTP header cannot hold, as the
// specification requires. Connected MCP servers choose their tools' names.
func mcpHeaderValue(value string) string {
	if value == strings.TrimSpace(value) && !strings.ContainsFunc(value, func(r rune) bool { return r < ' ' || r > '~' }) &&
		!(strings.HasPrefix(value, "=?base64?") && strings.HasSuffix(value, "?=")) {
		return value
	}
	return "=?base64?" + base64.StdEncoding.EncodeToString([]byte(value)) + "?="
}

func (c *MCPClient) statusError(resp *http.Response, body []byte) error {
	status := resp.StatusCode
	text := strings.TrimSpace(string(body))
	if len(text) > 500 {
		text = strings.ToValidUTF8(text[:500], "") + "…"
	}
	apiErr := &APIError{Code: ErrCodeAPIError, Message: fmt.Sprintf("MCP server answered HTTP %d: %s", status, text), StatusCode: status}
	switch {
	case status >= 300 && status < 400:
		apiErr.Message = fmt.Sprintf("MCP server answered HTTP %d, a redirect to %q", status, resp.Header.Get("Location"))
		apiErr.SuggestedFix = "Log in with the address the redirect leads to; hab does not follow redirects here."
	case status == http.StatusUnauthorized:
		apiErr.Code, apiErr.Category = ErrCodeAuthenticationError, "authentication"
	case status == http.StatusForbidden:
		apiErr.Code, apiErr.Category = ErrCodePermissionDenied, "authorization"
		apiErr.SuggestedFix = "Use a Home Assistant administrator account, or --api assist, which any account can use."
	case status == http.StatusNotFound:
		apiErr.Code, apiErr.Category = ErrCodeNotFound, "not_found"
		if c.API != "" {
			apiErr.SuggestedFix = "Check the --api ID, that Home Assistant is 2026.8 or later, and that the 'Model Context Protocol Server' integration is set up."
		} else {
			apiErr.SuggestedFix = "Check that Home Assistant is 2025.11 or later and has the 'Model Context Protocol Server' integration."
			apiErr.SuggestedCommands = []string{"hab integration flow start mcp_server --json"}
		}
	case isGatewayStatus(status):
		// The request may have reached Home Assistant, so this is not a plain refusal.
		apiErr.Code, apiErr.Category, apiErr.Retryable = ErrCodeConnectionError, "connection", true
	}
	return apiErr
}
