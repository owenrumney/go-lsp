package server

import (
	"context"
	"testing"
	"time"

	"github.com/owenrumney/go-lsp/internal/jsonrpc"
	"github.com/owenrumney/go-lsp/lsp"
)

type slowHoverHandler struct {
	delay time.Duration
}

func (h *slowHoverHandler) Initialize(_ context.Context, _ *lsp.InitializeParams) (*lsp.InitializeResult, error) {
	return &lsp.InitializeResult{
		ServerInfo: &lsp.ServerInfo{Name: "timeout-test"},
	}, nil
}

func (h *slowHoverHandler) Shutdown(_ context.Context) error { return nil }

func (h *slowHoverHandler) Hover(ctx context.Context, _ *lsp.HoverParams) (*lsp.Hover, error) {
	select {
	case <-time.After(h.delay):
		return &lsp.Hover{
			Contents: lsp.NewHoverContents(lsp.PlainText, "done"),
		}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestRequestTimeout(t *testing.T) {
	c := startLifecycleServer(t, &slowHoverHandler{delay: 2 * time.Second}, WithRequestTimeout(50*time.Millisecond))
	c.callInto(1, "initialize", &lsp.InitializeParams{}, new(any))

	resp := c.call(2, "textDocument/hover", &lsp.HoverParams{})
	if resp.Error == nil {
		t.Fatal("expected error response due to timeout")
	}
	if resp.Error.Code != jsonrpc.CodeRequestCancelled {
		t.Errorf("expected code %d, got %d", jsonrpc.CodeRequestCancelled, resp.Error.Code)
	}
}

func TestNoTimeoutByDefault(t *testing.T) {
	c := startLifecycleServer(t, &slowHoverHandler{delay: 50 * time.Millisecond})
	c.callInto(1, "initialize", &lsp.InitializeParams{}, new(any))
	c.callInto(2, "textDocument/hover", &lsp.HoverParams{}, new(any))
}
