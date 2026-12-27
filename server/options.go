package server

import (
	"log/slog"
	"time"

	"github.com/owenrumney/go-lsp/document"
	"github.com/owenrumney/go-lsp/lsp"
)

// Option configures a Server.
type Option func(*Server)

// WithDebugUI enables the debug web UI on the given address (e.g. ":7100").
//
// An address without a host binds to loopback only, since the UI exposes
// captured LSP traffic; non-loopback websocket origins are rejected.
//
// This implies WithDebugCapture: even if the HTTP listener fails to bind (for
// example on a locked-down corporate machine), capture remains active so trace
// export still works. Bind failures are logged via the configured WithLogger
// and the server continues without the HTTP UI.
func WithDebugUI(addr string) Option {
	return func(s *Server) {
		s.debug.addr = addr
		s.debug.capture = true
	}
}

// WithDebugCapture enables in-memory capture of LSP traffic and logs without
// starting the HTTP debug UI. Capture has no port to bind, so it is safe to
// enable by default in production builds. The captured data feeds
// SaveDebugTrace and ExportDebugTrace.
func WithDebugCapture() Option {
	return func(s *Server) {
		s.debug.capture = true
	}
}

// WithLogger sets a logger for the server. The server logs lifecycle events,
// method dispatch, and errors. If not set, no logging is performed.
func WithLogger(logger *slog.Logger) Option {
	return func(s *Server) {
		s.logger = logger
	}
}

// WithDocumentStore makes the server keep store in sync with the client. The
// store is updated before the handler's own DidOpen/DidChange/DidClose (if
// implemented) run, and the server advertises incremental sync even when the
// handler has no sync methods. Required by Diagnoser.
func WithDocumentStore(store *document.Store) Option {
	return func(s *Server) {
		s.store = store
	}
}

// WithDiagnosticsDebounce sets the idle time after the last didChange before
// Diagnose runs. Defaults to DefaultDiagnosticsDebounce. Zero runs on every
// change. didOpen always runs Diagnose immediately.
func WithDiagnosticsDebounce(d time.Duration) Option {
	return func(s *Server) {
		s.diagnosticsDebounce = d
	}
}

// WithMethodMiddleware adds inbound JSON-RPC request middleware.
func WithMethodMiddleware(middleware ...MethodMiddleware) Option {
	return func(s *Server) {
		s.methodMiddleware = append(s.methodMiddleware, middleware...)
	}
}

// WithNotificationMiddleware adds inbound JSON-RPC notification middleware.
func WithNotificationMiddleware(middleware ...NotificationMiddleware) Option {
	return func(s *Server) {
		s.notificationMiddleware = append(s.notificationMiddleware, middleware...)
	}
}

// WithRequestTimeout sets a default timeout for all incoming JSON-RPC requests.
// If a handler does not respond within the timeout, the request context is
// cancelled and the client receives a RequestCancelled error. A zero duration
// means no timeout (the default).
func WithRequestTimeout(d time.Duration) Option {
	return func(s *Server) {
		s.limits.requestTimeout = d
	}
}

// WithClientCallTimeout bounds how long server-to-client requests such as
// ApplyEdit or Configuration wait for a response. Zero (the default) waits
// until the request context is done. Requests that wait on user interaction,
// such as ShowMessageRequest, are subject to the same timeout. The timeout
// bounds the wait for a reply; it cannot interrupt a write blocked on a
// client that has stopped reading.
func WithClientCallTimeout(d time.Duration) Option {
	return func(s *Server) {
		s.limits.clientCallTimeout = d
	}
}

// WithMaxConcurrentRequests limits how many inbound JSON-RPC requests may run at once.
// A value <= 0 keeps the default unlimited behavior. Notifications are unaffected.
func WithMaxConcurrentRequests(n int) Option {
	return func(s *Server) {
		s.limits.maxConcurrentRequests = n
	}
}

// CapabilityOptions configures detailed server capabilities that cannot be
// inferred from handler interfaces alone.
//
// These options enrich auto-detected capabilities. A feature is only advertised
// when the handler implements the corresponding handler interface.
type CapabilityOptions struct {
	Completion           *lsp.CompletionOptions
	SignatureHelp        *lsp.SignatureHelpOptions
	CodeAction           *lsp.CodeActionOptions
	ExecuteCommand       *lsp.ExecuteCommandOptions
	SemanticTokens       *lsp.SemanticTokensOptions
	OnTypeFormatting     *lsp.DocumentOnTypeFormattingOptions
	NotebookSync         *lsp.NotebookDocumentSyncOptions
	FileOperationFilters []lsp.FileOperationFilter
	PositionEncoding     *lsp.PositionEncodingKind
}

// WithCapabilityOptions configures detailed LSP capability options.
func WithCapabilityOptions(opts CapabilityOptions) Option {
	return func(s *Server) {
		s.capabilityOptions = opts
	}
}

// WithCompletionOptions configures textDocument/completion capability options.
func WithCompletionOptions(opts lsp.CompletionOptions) Option {
	return func(s *Server) {
		s.capabilityOptions.Completion = &opts
	}
}

// WithSignatureHelpOptions configures textDocument/signatureHelp capability options.
func WithSignatureHelpOptions(opts lsp.SignatureHelpOptions) Option {
	return func(s *Server) {
		s.capabilityOptions.SignatureHelp = &opts
	}
}

// WithCodeActionOptions configures textDocument/codeAction capability options.
func WithCodeActionOptions(opts lsp.CodeActionOptions) Option {
	return func(s *Server) {
		s.capabilityOptions.CodeAction = &opts
	}
}

// WithExecuteCommandOptions configures workspace/executeCommand capability options.
func WithExecuteCommandOptions(opts lsp.ExecuteCommandOptions) Option {
	return func(s *Server) {
		s.capabilityOptions.ExecuteCommand = &opts
	}
}

// WithOnTypeFormattingOptions configures the onTypeFormatting capability.
// Required for DocumentOnTypeFormattingHandler to be advertised, since the
// trigger characters cannot be inferred.
func WithOnTypeFormattingOptions(opts lsp.DocumentOnTypeFormattingOptions) Option {
	return func(s *Server) {
		s.capabilityOptions.OnTypeFormatting = &opts
	}
}

// WithNotebookSyncOptions configures the notebookDocumentSync capability.
// Required for NotebookDocumentSyncHandler to be advertised, since the
// notebook selector cannot be inferred.
func WithNotebookSyncOptions(opts lsp.NotebookDocumentSyncOptions) Option {
	return func(s *Server) {
		s.capabilityOptions.NotebookSync = &opts
	}
}

// WithSemanticTokensOptions configures semantic token capability options,
// including the required token legend.
func WithSemanticTokensOptions(opts lsp.SemanticTokensOptions) Option {
	return func(s *Server) {
		s.capabilityOptions.SemanticTokens = &opts
	}
}

// WithFileOperationFilters configures the file filters used for workspace file
// operation capabilities such as willCreate, willRename, and willDelete.
func WithFileOperationFilters(filters []lsp.FileOperationFilter) Option {
	return func(s *Server) {
		s.capabilityOptions.FileOperationFilters = append([]lsp.FileOperationFilter(nil), filters...)
	}
}

// WithPositionEncoding advertises the position encoding used by this server.
// If unset, the LSP default of UTF-16 applies.
func WithPositionEncoding(encoding lsp.PositionEncodingKind) Option {
	return func(s *Server) {
		s.capabilityOptions.PositionEncoding = &encoding
	}
}
