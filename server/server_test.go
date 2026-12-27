package server

import (
	"context"
	"io"
	"slices"
	"testing"

	"github.com/owenrumney/go-lsp/lsp"
)

// mockHandler implements LifecycleHandler, TextDocumentSyncHandler, and HoverHandler.
type mockHandler struct {
	initialized bool
	opened      []lsp.DocumentURI
}

func (m *mockHandler) Initialize(_ context.Context, _ *lsp.InitializeParams) (*lsp.InitializeResult, error) {
	m.initialized = true
	return &lsp.InitializeResult{
		ServerInfo: &lsp.ServerInfo{Name: "test-server", Version: "0.1.0"},
	}, nil
}

func (m *mockHandler) Shutdown(_ context.Context) error {
	return nil
}

func (m *mockHandler) DidOpen(_ context.Context, params *lsp.DidOpenTextDocumentParams) error {
	m.opened = append(m.opened, params.TextDocument.URI)
	return nil
}

func (m *mockHandler) DidChange(_ context.Context, _ *lsp.DidChangeTextDocumentParams) error {
	return nil
}

func (m *mockHandler) DidClose(_ context.Context, _ *lsp.DidCloseTextDocumentParams) error {
	return nil
}

func (m *mockHandler) Hover(_ context.Context, _ *lsp.HoverParams) (*lsp.Hover, error) {
	return &lsp.Hover{
		Contents: lsp.NewHoverContents(lsp.Markdown, "Hello from hover"),
	}, nil
}

func TestBuildCapabilities(t *testing.T) {
	h := &mockHandler{}
	caps := buildCapabilities(h)

	if caps.HoverProvider == nil || !*caps.HoverProvider {
		t.Error("expected HoverProvider to be true")
	}
	if caps.TextDocumentSync == nil {
		t.Fatal("expected TextDocumentSync to be set")
	}
	if caps.TextDocumentSync.Change != lsp.SyncIncremental {
		t.Errorf("expected SyncIncremental, got %d", caps.TextDocumentSync.Change)
	}
	if caps.CompletionProvider != nil {
		t.Error("expected CompletionProvider to be nil (not implemented)")
	}
}

type richCapabilityHandler struct {
	mockHandler
}

func (h *richCapabilityHandler) Completion(_ context.Context, _ *lsp.CompletionParams) (*lsp.CompletionList, error) {
	return &lsp.CompletionList{}, nil
}

func (h *richCapabilityHandler) ResolveCompletionItem(_ context.Context, item *lsp.CompletionItem) (*lsp.CompletionItem, error) {
	return item, nil
}

func (h *richCapabilityHandler) SignatureHelp(_ context.Context, _ *lsp.SignatureHelpParams) (*lsp.SignatureHelp, error) {
	return &lsp.SignatureHelp{}, nil
}

func (h *richCapabilityHandler) CodeAction(_ context.Context, _ *lsp.CodeActionParams) ([]lsp.CodeAction, error) {
	return nil, nil
}

func (h *richCapabilityHandler) ResolveCodeAction(_ context.Context, action *lsp.CodeAction) (*lsp.CodeAction, error) {
	return action, nil
}

func (h *richCapabilityHandler) ExecuteCommand(_ context.Context, _ *lsp.ExecuteCommandParams) (any, error) {
	return nil, nil
}

func (h *richCapabilityHandler) SemanticTokensFull(_ context.Context, _ *lsp.SemanticTokensParams) (*lsp.SemanticTokens, error) {
	return &lsp.SemanticTokens{}, nil
}

func (h *richCapabilityHandler) SemanticTokensDelta(_ context.Context, _ *lsp.SemanticTokensDeltaParams) (*lsp.SemanticTokensDelta, error) {
	return &lsp.SemanticTokensDelta{}, nil
}

func (h *richCapabilityHandler) SemanticTokensRange(_ context.Context, _ *lsp.SemanticTokensRangeParams) (*lsp.SemanticTokens, error) {
	return &lsp.SemanticTokens{}, nil
}

func (h *richCapabilityHandler) WillCreateFiles(_ context.Context, _ *lsp.CreateFilesParams) (*lsp.WorkspaceEdit, error) {
	return nil, nil
}

func TestApplyCapabilityOptions(t *testing.T) {
	h := &richCapabilityHandler{}
	caps := buildCapabilities(h)
	folder := lsp.FileOperationPatternKindFolder
	applyCapabilityOptions(&caps, h, CapabilityOptions{
		PositionEncoding: new(lsp.PositionEncodingUTF8),
		Completion: &lsp.CompletionOptions{
			TriggerCharacters: []string{"."},
		},
		SignatureHelp: &lsp.SignatureHelpOptions{
			TriggerCharacters: []string{"("},
		},
		CodeAction: &lsp.CodeActionOptions{
			CodeActionKinds: []lsp.CodeActionKind{lsp.CodeActionQuickFix},
		},
		ExecuteCommand: &lsp.ExecuteCommandOptions{
			Commands: []string{"test.generateDebugBundle"},
		},
		SemanticTokens: &lsp.SemanticTokensOptions{
			Legend: lsp.SemanticTokensLegend{
				TokenTypes:     []string{"type", "function"},
				TokenModifiers: []string{"declaration"},
			},
		},
		FileOperationFilters: []lsp.FileOperationFilter{
			{
				Pattern: lsp.FileOperationPattern{
					Glob:    "**/*.test",
					Matches: &folder,
				},
			},
		},
	})

	t.Run("position encoding", func(t *testing.T) {
		if caps.PositionEncoding == nil || *caps.PositionEncoding != lsp.PositionEncodingUTF8 {
			t.Fatalf("position encoding = %v", caps.PositionEncoding)
		}
	})
	t.Run("completion", func(t *testing.T) {
		assertItems(t, caps.CompletionProvider.TriggerCharacters, ".")
		assertEnabled(t, caps.CompletionProvider.ResolveProvider)
	})
	t.Run("signature help", func(t *testing.T) {
		assertItems(t, caps.SignatureHelpProvider.TriggerCharacters, "(")
	})
	t.Run("code action", func(t *testing.T) {
		assertItems(t, caps.CodeActionProvider.CodeActionKinds, lsp.CodeActionQuickFix)
		assertEnabled(t, caps.CodeActionProvider.ResolveProvider)
	})
	t.Run("execute command", func(t *testing.T) {
		assertItems(t, caps.ExecuteCommandProvider.Commands, "test.generateDebugBundle")
	})
	t.Run("semantic tokens", func(t *testing.T) {
		assertItems(t, caps.SemanticTokensProvider.Legend.TokenTypes, "type", "function")
		if caps.SemanticTokensProvider.Full == nil {
			t.Fatal("expected semantic full support")
		}
		assertEnabled(t, caps.SemanticTokensProvider.Full.Delta)
		assertEnabled(t, caps.SemanticTokensProvider.Range)
	})
	t.Run("file operation filters", func(t *testing.T) {
		filters := caps.Workspace.FileOperations.WillCreate.Filters
		if len(filters) != 1 || filters[0].Pattern.Glob != "**/*.test" || filters[0].Pattern.Matches == nil || *filters[0].Pattern.Matches != folder {
			t.Fatalf("file operation filters = %#v", filters)
		}
	})
}

func assertItems[T comparable](t *testing.T, got []T, want ...T) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func assertEnabled(t *testing.T, got *bool) {
	t.Helper()
	if got == nil || !*got {
		t.Fatal("expected the capability to be enabled")
	}
}

func TestCapabilityOptionsDoNotAdvertiseMissingHandlers(t *testing.T) {
	h := &mockHandler{}
	caps := buildCapabilities(h)
	applyCapabilityOptions(&caps, h, CapabilityOptions{
		Completion: &lsp.CompletionOptions{TriggerCharacters: []string{"."}},
		ExecuteCommand: &lsp.ExecuteCommandOptions{
			Commands: []string{"test.generateDebugBundle"},
		},
	})

	if caps.CompletionProvider != nil {
		t.Fatal("did not expect completion provider without handler")
	}
	if caps.ExecuteCommandProvider != nil {
		t.Fatal("did not expect execute command provider without handler")
	}
}

func TestMergeCapabilitiesPreservesExplicitInitializeCapabilities(t *testing.T) {
	explicit := &lsp.ServerCapabilities{
		CompletionProvider: &lsp.CompletionOptions{
			TriggerCharacters: []string{"#"},
		},
	}
	auto := &lsp.ServerCapabilities{
		CompletionProvider: &lsp.CompletionOptions{
			TriggerCharacters: []string{"."},
			ResolveProvider:   &enabled,
		},
		ExecuteCommandProvider: &lsp.ExecuteCommandOptions{
			Commands: []string{"test.command"},
		},
	}

	mergeCapabilities(explicit, auto)

	if got := explicit.CompletionProvider.TriggerCharacters; len(got) != 1 || got[0] != "#" {
		t.Fatalf("completion triggers = %v", got)
	}
	if explicit.CompletionProvider.ResolveProvider != nil {
		t.Fatal("explicit completion provider should not be enriched by merge")
	}
	if got := explicit.ExecuteCommandProvider.Commands; len(got) != 1 || got[0] != "test.command" {
		t.Fatalf("commands = %v", got)
	}
}

type pipeRWC struct {
	io.Reader
	io.Writer
}

func (pipeRWC) Close() error { return nil }

func TestServerInitializeHandshake(t *testing.T) {
	h := &mockHandler{}
	c := startLifecycleServer(t, h)

	var result lsp.InitializeResult
	c.callInto(1, "initialize", &lsp.InitializeParams{}, &result)

	if result.ServerInfo == nil || result.ServerInfo.Name != "test-server" {
		t.Error("expected server info to be set")
	}
	if result.Capabilities.HoverProvider == nil || !*result.Capabilities.HoverProvider {
		t.Error("expected HoverProvider capability")
	}
	if result.Capabilities.TextDocumentSync == nil {
		t.Error("expected TextDocumentSync capability")
	}
	if !h.initialized {
		t.Error("handler was not initialized")
	}

	var hover lsp.Hover
	c.callInto(2, "textDocument/hover", &lsp.HoverParams{
		TextDocumentPositionParams: lsp.TextDocumentPositionParams{
			TextDocument: lsp.TextDocumentIdentifier{URI: "file:///test.go"},
		},
	}, &hover)
	if hover.Contents.Value() != "Hello from hover" {
		t.Errorf("hover contents = %q, want %q", hover.Contents.Value(), "Hello from hover")
	}
}
