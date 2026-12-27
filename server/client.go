package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/owenrumney/go-lsp/internal/jsonrpc"
	"github.com/owenrumney/go-lsp/lsp"
)

// Client provides methods for server-to-client communication.
type Client struct {
	conn *jsonrpc.Conn
}

func newClient(conn *jsonrpc.Conn) *Client {
	return &Client{conn: conn}
}

// PublishDiagnostics sends a textDocument/publishDiagnostics notification to the client.
func (c *Client) PublishDiagnostics(ctx context.Context, params *lsp.PublishDiagnosticsParams) error {
	return c.conn.Notify(ctx, "textDocument/publishDiagnostics", params)
}

// ShowMessage sends a window/showMessage notification to the client.
func (c *Client) ShowMessage(ctx context.Context, params *lsp.ShowMessageParams) error {
	return c.conn.Notify(ctx, "window/showMessage", params)
}

// LogMessage sends a window/logMessage notification to the client.
func (c *Client) LogMessage(ctx context.Context, params *lsp.LogMessageParams) error {
	return c.conn.Notify(ctx, "window/logMessage", params)
}

// Progress sends a $/progress notification to the client.
func (c *Client) Progress(ctx context.Context, params *lsp.ProgressParams) error {
	return c.conn.Notify(ctx, "$/progress", params)
}

// ShowMessageRequest sends a window/showMessageRequest to the client and waits for a response.
func (c *Client) ShowMessageRequest(ctx context.Context, params *lsp.ShowMessageRequestParams) (*lsp.MessageActionItem, error) {
	return call[lsp.MessageActionItem](ctx, c.conn, "window/showMessageRequest", params)
}

// CreateWorkDoneProgress sends a window/workDoneProgress/create request to the client.
// This must be called before sending $/progress notifications with the same token.
func (c *Client) CreateWorkDoneProgress(ctx context.Context, params *lsp.WorkDoneProgressCreateParams) error {
	_, err := call[json.RawMessage](ctx, c.conn, "window/workDoneProgress/create", params)
	return err
}

// Configuration sends a workspace/configuration request to the client and waits for a response.
func (c *Client) Configuration(ctx context.Context, params *lsp.ConfigurationParams) ([]json.RawMessage, error) {
	result, err := call[[]json.RawMessage](ctx, c.conn, "workspace/configuration", params)
	if err != nil || result == nil {
		return nil, err
	}
	return *result, nil
}

// ApplyEdit sends a workspace/applyEdit request to the client and waits for a response.
func (c *Client) ApplyEdit(ctx context.Context, params *lsp.ApplyWorkspaceEditParams) (*lsp.ApplyWorkspaceEditResult, error) {
	return call[lsp.ApplyWorkspaceEditResult](ctx, c.conn, "workspace/applyEdit", params)
}

// RegisterCapability sends a client/registerCapability request to the client.
func (c *Client) RegisterCapability(ctx context.Context, params *lsp.RegistrationParams) error {
	_, err := call[json.RawMessage](ctx, c.conn, "client/registerCapability", params)
	return err
}

// UnregisterCapability sends a client/unregisterCapability request to the client.
func (c *Client) UnregisterCapability(ctx context.Context, params *lsp.UnregistrationParams) error {
	_, err := call[json.RawMessage](ctx, c.conn, "client/unregisterCapability", params)
	return err
}

// InlayHintRefresh sends a workspace/inlayHint/refresh request to the client.
func (c *Client) InlayHintRefresh(ctx context.Context) error {
	_, err := call[json.RawMessage](ctx, c.conn, "workspace/inlayHint/refresh", nil)
	return err
}

// InlineValueRefresh sends a workspace/inlineValue/refresh request to the client.
func (c *Client) InlineValueRefresh(ctx context.Context) error {
	_, err := call[json.RawMessage](ctx, c.conn, "workspace/inlineValue/refresh", nil)
	return err
}

// DiagnosticRefresh sends a workspace/diagnostic/refresh request to the client.
func (c *Client) DiagnosticRefresh(ctx context.Context) error {
	_, err := call[json.RawMessage](ctx, c.conn, "workspace/diagnostic/refresh", nil)
	return err
}

// CodeLensRefresh sends a workspace/codeLens/refresh request to the client.
func (c *Client) CodeLensRefresh(ctx context.Context) error {
	_, err := call[json.RawMessage](ctx, c.conn, "workspace/codeLens/refresh", nil)
	return err
}

// SemanticTokensRefresh sends a workspace/semanticTokens/refresh request to the client.
func (c *Client) SemanticTokensRefresh(ctx context.Context) error {
	_, err := call[json.RawMessage](ctx, c.conn, "workspace/semanticTokens/refresh", nil)
	return err
}

// Notify sends a custom notification to the client.
func (c *Client) Notify(ctx context.Context, method string, params any) error {
	return c.conn.Notify(ctx, method, params)
}

// ShowDocument sends a window/showDocument request to the client and waits for a response.
func (c *Client) ShowDocument(ctx context.Context, params *lsp.ShowDocumentParams) (*lsp.ShowDocumentResult, error) {
	return call[lsp.ShowDocumentResult](ctx, c.conn, "window/showDocument", params)
}

// call sends a request and decodes its result, returning nil for a null result.
func call[T any](ctx context.Context, conn *jsonrpc.Conn, method string, params any) (*T, error) {
	_, name, _ := strings.Cut(method, "/")
	resp, err := conn.Call(ctx, method, params)
	if err != nil {
		return nil, err
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("%s: %s", name, resp.Error.Message)
	}
	if jsonrpc.IsNull(resp.Result) {
		return nil, nil
	}
	var result T
	if err := json.Unmarshal(resp.Result, &result); err != nil {
		return nil, fmt.Errorf("%s: decode result: %w", name, err)
	}
	return &result, nil
}
