package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/owenrumney/go-lsp/document"
	"github.com/owenrumney/go-lsp/internal/debugui"
	"github.com/owenrumney/go-lsp/internal/jsonrpc"
	"github.com/owenrumney/go-lsp/lsp"
)

// ErrExitWithoutShutdown is returned by Run when exit arrives without a
// preceding shutdown request.
var ErrExitWithoutShutdown = errors.New("server: exit notification received before shutdown")

const (
	lifecycleUninitialized int32 = iota
	lifecycleInitializing
	lifecycleInitialized
)

// Server is an LSP server that dispatches JSON-RPC messages to handler interfaces.
type Server struct {
	handler                any
	conn                   *jsonrpc.Conn
	Client                 *Client
	lifecycle              atomic.Int32
	shutdown               atomic.Bool
	customMethods          map[string]jsonrpc.MethodHandler
	customNotifications    map[string]jsonrpc.NotificationHandler
	debug                  debugState
	logger                 *slog.Logger
	limits                 connLimits
	capabilityOptions      CapabilityOptions
	methodMiddleware       []MethodMiddleware
	notificationMiddleware []NotificationMiddleware
	store                  *document.Store
	diagnostics            *diagnosticsEngine
	diagnosticsDebounce    time.Duration
}

type debugState struct {
	addr     string
	capture  bool
	recorder *debugui.Recorder
	ui       *debugui.DebugUI
}

// connLimits holds connection limits; zero values mean unlimited.
type connLimits struct {
	requestTimeout        time.Duration
	clientCallTimeout     time.Duration
	maxConcurrentRequests int
}

// NewServer creates a new LSP server with the given handler.
// The handler must implement LifecycleHandler at minimum.
// Panics if the handler implements Diagnoser without WithDocumentStore.
func NewServer(handler LifecycleHandler, opts ...Option) *Server {
	s := &Server{
		handler:             handler,
		customMethods:       make(map[string]jsonrpc.MethodHandler),
		customNotifications: make(map[string]jsonrpc.NotificationHandler),
		diagnosticsDebounce: DefaultDiagnosticsDebounce,
	}
	for _, opt := range opts {
		opt(s)
	}
	if _, ok := handler.(Diagnoser); ok && s.store == nil {
		panic("server: Diagnoser requires WithDocumentStore")
	}
	return s
}

// DebugHandler returns a slog.Handler that records log entries into the debug
// trace (and surfaces them in the debug UI when enabled). Returns nil if
// neither WithDebugCapture nor WithDebugUI was set. Must be called after Run
// has started.
//
// Usage: logger := slog.New(srv.DebugHandler())
func (s *Server) DebugHandler() slog.Handler {
	if s.debug.recorder == nil {
		return nil
	}
	return s.debug.recorder.SlogHandler()
}

// HandleMethod registers a custom JSON-RPC method handler.
// This must be called before Run. Custom methods are subject to the LSP
// lifecycle: rejected with ServerNotInitialized before initialize and with
// InvalidRequest after shutdown.
func (s *Server) HandleMethod(method string, handler jsonrpc.MethodHandler) {
	s.customMethods[method] = handler
}

// HandleNotification registers a custom JSON-RPC notification handler.
// This must be called before Run. Custom notifications are dropped outside
// the initialized window, like all notifications except exit.
func (s *Server) HandleNotification(method string, handler jsonrpc.NotificationHandler) {
	s.customNotifications[method] = handler
}

// Run starts the server, reading from and writing to rw.
//
// Run returns nil when the client completes the shutdown/exit handshake,
// ErrExitWithoutShutdown when exit arrives without a prior shutdown, the
// context error on cancellation, or the underlying read error otherwise.
func (s *Server) Run(ctx context.Context, rw io.ReadWriteCloser) error {
	rw = s.startDebugCapture(ctx, rw)

	dispatcher := jsonrpc.NewDispatcher()
	s.conn = jsonrpc.NewConn(rw, dispatcher)
	s.configureConn()
	s.Client = newClient(s.conn)
	if d, ok := s.handler.(Diagnoser); ok {
		s.diagnostics = newDiagnosticsEngine(s.store, d, s.Client, s.logger, s.diagnosticsDebounce)
	}

	if h, ok := s.handler.(ClientHandler); ok {
		h.SetClient(s.Client)
	}

	s.registerMethods(dispatcher)
	s.registerNotifications(dispatcher)
	dispatcher.SetUnknownMethodHandler(func(_ context.Context, method string, _ json.RawMessage) (any, error) {
		if respErr := s.checkRequestLifecycle(method); respErr != nil {
			return nil, respErr
		}
		return nil, jsonrpc.NewMethodNotFound(method)
	})

	s.registerCustom(dispatcher)

	if s.logger != nil {
		s.logger.Info("server starting")
	}

	err := s.conn.Serve(ctx)
	if s.diagnostics != nil {
		s.diagnostics.stop(diagnosticsStopTimeout)
	}
	if errors.Is(err, jsonrpc.ErrExit) {
		if s.shutdown.Load() {
			return nil
		}
		return ErrExitWithoutShutdown
	}
	return err
}

// startDebugCapture taps rw and starts the debug UI, as configured.
func (s *Server) startDebugCapture(ctx context.Context, rw io.ReadWriteCloser) io.ReadWriteCloser {
	if !s.debug.capture && s.debug.addr == "" {
		return rw
	}
	s.debug.recorder = debugui.NewRecorder()
	rw = s.debug.recorder.Tap(rw)
	if s.debug.addr == "" {
		return rw
	}
	s.debug.ui = debugui.New(s.debug.addr, s.debug.recorder)
	if err := s.debug.ui.ListenAndServe(ctx); err != nil {
		if s.logger != nil {
			s.logger.Warn("debugui: HTTP UI unavailable, continuing with capture only",
				"addr", s.debug.addr, "err", err)
		}
		s.debug.ui = nil
	}
	return rw
}

func (s *Server) configureConn() {
	if s.limits.requestTimeout > 0 {
		s.conn.SetRequestTimeout(s.limits.requestTimeout)
	}
	if s.limits.maxConcurrentRequests > 0 {
		s.conn.SetMaxConcurrentRequests(s.limits.maxConcurrentRequests)
	}
	if s.limits.clientCallTimeout > 0 {
		s.conn.SetCallTimeout(s.limits.clientCallTimeout)
	}
}

func (s *Server) registerCustom(d *jsonrpc.Dispatcher) {
	for method, handler := range s.customMethods {
		s.registerMethod(d, method, handler)
	}
	for method, handler := range s.customNotifications {
		s.registerNotification(d, method, handler)
	}
}

func (s *Server) registerMethods(d *jsonrpc.Dispatcher) {
	s.registerMethod(d, "initialize", s.handleInitialize)
	s.registerMethod(d, "shutdown", s.handleShutdown)

	registerIf(d, s, "textDocument/completion", CompletionHandler.Completion)
	registerIf(d, s, "completionItem/resolve", CompletionResolveHandler.ResolveCompletionItem)
	registerIf(d, s, "textDocument/hover", HoverHandler.Hover)
	registerIf(d, s, "textDocument/signatureHelp", SignatureHelpHandler.SignatureHelp)
	s.registerNavigation(d)
	registerIf(d, s, "textDocument/references", ReferencesHandler.References)
	registerIf(d, s, "textDocument/documentHighlight", DocumentHighlightHandler.DocumentHighlight)
	registerIf(d, s, "textDocument/documentSymbol", DocumentSymbolHandler.DocumentSymbol)
	registerIf(d, s, "textDocument/codeAction", CodeActionHandler.CodeAction)
	registerIf(d, s, "codeAction/resolve", CodeActionResolveHandler.ResolveCodeAction)
	registerIf(d, s, "textDocument/codeLens", CodeLensHandler.CodeLens)
	registerIf(d, s, "codeLens/resolve", CodeLensResolveHandler.ResolveCodeLens)
	registerIf(d, s, "textDocument/documentLink", DocumentLinkHandler.DocumentLink)
	registerIf(d, s, "documentLink/resolve", DocumentLinkResolveHandler.ResolveDocumentLink)
	registerIf(d, s, "textDocument/documentColor", DocumentColorHandler.DocumentColor)
	registerIf(d, s, "textDocument/colorPresentation", ColorPresentationHandler.ColorPresentation)
	registerIf(d, s, "textDocument/formatting", DocumentFormattingHandler.Formatting)
	registerIf(d, s, "textDocument/rangeFormatting", DocumentRangeFormattingHandler.RangeFormatting)
	registerIf(d, s, "textDocument/onTypeFormatting", DocumentOnTypeFormattingHandler.OnTypeFormatting)
	registerIf(d, s, "textDocument/rename", RenameHandler.Rename)
	registerIf(d, s, "textDocument/prepareRename", PrepareRenameHandler.PrepareRename)
	registerIf(d, s, "textDocument/foldingRange", FoldingRangeHandler.FoldingRange)
	registerIf(d, s, "textDocument/selectionRange", SelectionRangeHandler.SelectionRange)
	registerIf(d, s, "textDocument/linkedEditingRange", LinkedEditingRangeHandler.LinkedEditingRange)
	registerIf(d, s, "textDocument/moniker", MonikerHandler.Moniker)
	registerIf(d, s, "textDocument/willSaveWaitUntil", TextDocumentWillSaveWaitUntilHandler.WillSaveWaitUntil)
	// The 3.17 WorkspaceSymbol variant takes precedence.
	if h, ok := s.handler.(WorkspaceSymbolsHandler); ok {
		s.registerMethod(d, "workspace/symbol", typedHandler(h, WorkspaceSymbolsHandler.WorkspaceSymbols))
	} else {
		registerIf(d, s, "workspace/symbol", WorkspaceSymbolHandler.WorkspaceSymbol)
	}
	registerIf(d, s, "workspaceSymbol/resolve", WorkspaceSymbolResolveHandler.ResolveWorkspaceSymbol)
	registerIf(d, s, "workspace/executeCommand", ExecuteCommandHandler.ExecuteCommand)
	registerIf(d, s, "workspace/willCreateFiles", WillCreateFilesHandler.WillCreateFiles)
	registerIf(d, s, "workspace/willRenameFiles", WillRenameFilesHandler.WillRenameFiles)
	registerIf(d, s, "workspace/willDeleteFiles", WillDeleteFilesHandler.WillDeleteFiles)

	registerIf(d, s, "textDocument/prepareCallHierarchy", CallHierarchyHandler.PrepareCallHierarchy)
	registerIf(d, s, "callHierarchy/incomingCalls", CallHierarchyHandler.IncomingCalls)
	registerIf(d, s, "callHierarchy/outgoingCalls", CallHierarchyHandler.OutgoingCalls)
	registerIf(d, s, "textDocument/prepareTypeHierarchy", TypeHierarchyHandler.PrepareTypeHierarchy)
	registerIf(d, s, "typeHierarchy/supertypes", TypeHierarchyHandler.Supertypes)
	registerIf(d, s, "typeHierarchy/subtypes", TypeHierarchyHandler.Subtypes)

	registerIf(d, s, "textDocument/inlayHint", InlayHintHandler.InlayHint)
	registerIf(d, s, "inlayHint/resolve", InlayHintResolveHandler.ResolveInlayHint)
	registerIf(d, s, "textDocument/inlineValue", InlineValueHandler.InlineValue)
	registerIf(d, s, "textDocument/diagnostic", DocumentDiagnosticHandler.DocumentDiagnostic)
	registerIf(d, s, "workspace/diagnostic", WorkspaceDiagnosticHandler.WorkspaceDiagnostic)

	registerIf(d, s, "textDocument/semanticTokens/full", SemanticTokensFullHandler.SemanticTokensFull)
	registerIf(d, s, "textDocument/semanticTokens/full/delta", SemanticTokensDeltaHandler.SemanticTokensDelta)
	registerIf(d, s, "textDocument/semanticTokens/range", SemanticTokensRangeHandler.SemanticTokensRange)
}

func (s *Server) registerNavigation(d *jsonrpc.Dispatcher) {
	// The Link variants take precedence over the Location variants.
	if h, ok := s.handler.(DeclarationLinkHandler); ok {
		s.registerMethod(d, "textDocument/declaration", typedHandler(h, DeclarationLinkHandler.DeclarationLinks))
	} else {
		registerIf(d, s, "textDocument/declaration", DeclarationHandler.Declaration)
	}
	if h, ok := s.handler.(DefinitionLinkHandler); ok {
		s.registerMethod(d, "textDocument/definition", typedHandler(h, DefinitionLinkHandler.DefinitionLinks))
	} else {
		registerIf(d, s, "textDocument/definition", DefinitionHandler.Definition)
	}
	if h, ok := s.handler.(TypeDefinitionLinkHandler); ok {
		s.registerMethod(d, "textDocument/typeDefinition", typedHandler(h, TypeDefinitionLinkHandler.TypeDefinitionLinks))
	} else {
		registerIf(d, s, "textDocument/typeDefinition", TypeDefinitionHandler.TypeDefinition)
	}
	if h, ok := s.handler.(ImplementationLinkHandler); ok {
		s.registerMethod(d, "textDocument/implementation", typedHandler(h, ImplementationLinkHandler.ImplementationLinks))
	} else {
		registerIf(d, s, "textDocument/implementation", ImplementationHandler.Implementation)
	}
}

func (s *Server) registerNotifications(d *jsonrpc.Dispatcher) {
	s.registerNotification(d, "initialized", func(_ context.Context, _ json.RawMessage) error {
		return nil
	})

	s.registerNotification(d, "exit", func(_ context.Context, _ json.RawMessage) error {
		return jsonrpc.ErrExit
	})

	if _, ok := s.handler.(TextDocumentSyncHandler); ok || s.store != nil {
		s.registerNotification(d, "textDocument/didOpen", notifHandler(s, (*Server).didOpen))
		s.registerNotification(d, "textDocument/didChange", notifHandler(s, (*Server).didChange))
		s.registerNotification(d, "textDocument/didClose", notifHandler(s, (*Server).didClose))
	}

	if h, ok := s.handler.(TextDocumentSaveHandler); ok {
		s.registerNotification(d, "textDocument/didSave", notifHandler(h, TextDocumentSaveHandler.DidSave))
	}

	if h, ok := s.handler.(TextDocumentWillSaveHandler); ok {
		s.registerNotification(d, "textDocument/willSave", notifHandler(h, TextDocumentWillSaveHandler.WillSave))
	}

	if h, ok := s.handler.(SetTraceHandler); ok {
		s.registerNotification(d, "$/setTrace", notifHandler(h, SetTraceHandler.SetTrace))
	}

	if h, ok := s.handler.(WorkDoneProgressCancelHandler); ok {
		s.registerNotification(d, "window/workDoneProgress/cancel", notifHandler(h, WorkDoneProgressCancelHandler.WorkDoneProgressCancel))
	}

	s.registerWorkspaceNotifications(d)
	s.registerNotebookNotifications(d)
}

func (s *Server) registerWorkspaceNotifications(d *jsonrpc.Dispatcher) {
	if h, ok := s.handler.(WorkspaceFoldersHandler); ok {
		s.registerNotification(d, "workspace/didChangeWorkspaceFolders", notifHandler(h, WorkspaceFoldersHandler.DidChangeWorkspaceFolders))
	}

	if h, ok := s.handler.(DidChangeConfigurationHandler); ok {
		s.registerNotification(d, "workspace/didChangeConfiguration", notifHandler(h, DidChangeConfigurationHandler.DidChangeConfiguration))
	}

	if h, ok := s.handler.(DidChangeWatchedFilesHandler); ok {
		s.registerNotification(d, "workspace/didChangeWatchedFiles", notifHandler(h, DidChangeWatchedFilesHandler.DidChangeWatchedFiles))
	}

	if h, ok := s.handler.(DidCreateFilesHandler); ok {
		s.registerNotification(d, "workspace/didCreateFiles", notifHandler(h, DidCreateFilesHandler.DidCreateFiles))
	}
	if h, ok := s.handler.(DidRenameFilesHandler); ok {
		s.registerNotification(d, "workspace/didRenameFiles", notifHandler(h, DidRenameFilesHandler.DidRenameFiles))
	}
	if h, ok := s.handler.(DidDeleteFilesHandler); ok {
		s.registerNotification(d, "workspace/didDeleteFiles", notifHandler(h, DidDeleteFilesHandler.DidDeleteFiles))
	}
}

func (s *Server) registerNotebookNotifications(d *jsonrpc.Dispatcher) {
	h, ok := s.handler.(NotebookDocumentSyncHandler)
	if !ok {
		return
	}
	s.registerNotification(d, "notebookDocument/didOpen", notifHandler(h, NotebookDocumentSyncHandler.DidOpenNotebookDocument))
	s.registerNotification(d, "notebookDocument/didChange", notifHandler(h, NotebookDocumentSyncHandler.DidChangeNotebookDocument))
	s.registerNotification(d, "notebookDocument/didSave", notifHandler(h, NotebookDocumentSyncHandler.DidSaveNotebookDocument))
	s.registerNotification(d, "notebookDocument/didClose", notifHandler(h, NotebookDocumentSyncHandler.DidCloseNotebookDocument))
}

func (s *Server) handleInitialize(ctx context.Context, params json.RawMessage) (any, error) {
	if !s.lifecycle.CompareAndSwap(lifecycleUninitialized, lifecycleInitializing) {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidRequest, "initialize already received")
	}

	var p lsp.InitializeParams
	if err := json.Unmarshal(params, &p); err != nil {
		s.lifecycle.Store(lifecycleUninitialized)
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, err.Error())
	}

	h := s.handler.(LifecycleHandler)
	result, err := h.Initialize(ctx, &p)
	if err != nil {
		// The spec allows the client to retry initialize after a failure.
		s.lifecycle.Store(lifecycleUninitialized)
		return nil, err
	}
	if result == nil {
		result = &lsp.InitializeResult{}
	}

	// Merge auto-detected capabilities.
	autoCaps := buildCapabilities(s.handler)
	if s.store != nil && autoCaps.TextDocumentSync == nil {
		autoCaps.TextDocumentSync = textDocumentSyncOptions(s.handler)
	}
	applyCapabilityOptions(&autoCaps, s.handler, s.capabilityOptions)
	mergeCapabilities(&result.Capabilities, &autoCaps)

	if s.debug.recorder != nil {
		s.debug.recorder.SetCapabilities(result.Capabilities)
	}

	s.lifecycle.Store(lifecycleInitialized)

	if s.logger != nil {
		serverName := ""
		if result.ServerInfo != nil {
			serverName = result.ServerInfo.Name
		}
		s.logger.Info("server initialized", "serverName", serverName)
	}

	return result, nil
}

func (s *Server) handleShutdown(ctx context.Context, _ json.RawMessage) (any, error) {
	if !s.shutdown.CompareAndSwap(false, true) {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidRequest, "shutdown already received")
	}
	if s.diagnostics != nil {
		s.diagnostics.stop(diagnosticsStopTimeout)
	}
	h := s.handler.(LifecycleHandler)
	err := h.Shutdown(ctx)

	if s.logger != nil {
		s.logger.Info("server shutdown")
	}

	return nil, err
}

func (s *Server) checkRequestLifecycle(method string) *jsonrpc.ResponseError {
	if s.shutdown.Load() {
		return jsonrpc.NewError(jsonrpc.CodeInvalidRequest, "request received after shutdown: "+method)
	}
	if method == "initialize" {
		// Single-use enforcement happens atomically in handleInitialize.
		return nil
	}
	if s.lifecycle.Load() != lifecycleInitialized {
		return jsonrpc.NewError(jsonrpc.CodeServerNotInitialized, "server not initialized")
	}
	return nil
}

// Sync notifications update the store, then run the handler hook, then the
// diagnostics engine. An error stops the chain, except on didClose where the
// diagnostics clear still runs.
func (s *Server) didOpen(ctx context.Context, p *lsp.DidOpenTextDocumentParams) error {
	if s.store != nil {
		if _, err := s.store.Open(p); err != nil {
			return err
		}
	}
	if h, ok := s.handler.(TextDocumentSyncHandler); ok {
		if err := h.DidOpen(ctx, p); err != nil {
			return err
		}
	}
	if s.diagnostics != nil {
		s.diagnostics.opened(p.TextDocument.URI)
	}
	return nil
}

func (s *Server) didChange(ctx context.Context, p *lsp.DidChangeTextDocumentParams) error {
	if s.store != nil {
		if _, err := s.store.Change(p); err != nil {
			return err
		}
	}
	if h, ok := s.handler.(TextDocumentSyncHandler); ok {
		if err := h.DidChange(ctx, p); err != nil {
			return err
		}
	}
	if s.diagnostics != nil {
		s.diagnostics.changed(p.TextDocument.URI)
	}
	return nil
}

func (s *Server) didClose(ctx context.Context, p *lsp.DidCloseTextDocumentParams) error {
	if s.store != nil {
		s.store.Close(p)
	}
	var err error
	if h, ok := s.handler.(TextDocumentSyncHandler); ok {
		err = h.DidClose(ctx, p)
	}
	// Clear even if the handler failed, or stale diagnostics stay in the editor.
	if s.diagnostics != nil {
		s.diagnostics.closed(ctx, p.TextDocument.URI)
	}
	return err
}

// Per the spec, notifications outside the initialized window are dropped, except exit.
func (s *Server) allowNotification(method string) bool {
	if method == "exit" {
		return true
	}
	return s.lifecycle.Load() == lifecycleInitialized && !s.shutdown.Load()
}

// mergeCapabilities fills in any auto-detected capabilities that weren't explicitly set.
func mergeCapabilities(dst, src *lsp.ServerCapabilities) {
	fillIfNil(&dst.PositionEncoding, src.PositionEncoding)
	fillIfNil(&dst.TextDocumentSync, src.TextDocumentSync)
	fillIfNil(&dst.NotebookDocumentSync, src.NotebookDocumentSync)
	fillIfNil(&dst.CompletionProvider, src.CompletionProvider)
	fillIfNil(&dst.HoverProvider, src.HoverProvider)
	fillIfNil(&dst.SignatureHelpProvider, src.SignatureHelpProvider)
	fillIfNil(&dst.DeclarationProvider, src.DeclarationProvider)
	fillIfNil(&dst.DefinitionProvider, src.DefinitionProvider)
	fillIfNil(&dst.TypeDefinitionProvider, src.TypeDefinitionProvider)
	fillIfNil(&dst.ImplementationProvider, src.ImplementationProvider)
	fillIfNil(&dst.ReferencesProvider, src.ReferencesProvider)
	fillIfNil(&dst.DocumentHighlightProvider, src.DocumentHighlightProvider)
	fillIfNil(&dst.DocumentSymbolProvider, src.DocumentSymbolProvider)
	fillIfNil(&dst.CodeActionProvider, src.CodeActionProvider)
	fillIfNil(&dst.CodeLensProvider, src.CodeLensProvider)
	fillIfNil(&dst.DocumentLinkProvider, src.DocumentLinkProvider)
	fillIfNil(&dst.ColorProvider, src.ColorProvider)
	fillIfNil(&dst.DocumentFormattingProvider, src.DocumentFormattingProvider)
	fillIfNil(&dst.DocumentRangeFormattingProvider, src.DocumentRangeFormattingProvider)
	fillIfNil(&dst.DocumentOnTypeFormattingProvider, src.DocumentOnTypeFormattingProvider)
	fillIfNil(&dst.RenameProvider, src.RenameProvider)
	fillIfNil(&dst.FoldingRangeProvider, src.FoldingRangeProvider)
	fillIfNil(&dst.SelectionRangeProvider, src.SelectionRangeProvider)
	fillIfNil(&dst.LinkedEditingRangeProvider, src.LinkedEditingRangeProvider)
	fillIfNil(&dst.CallHierarchyProvider, src.CallHierarchyProvider)
	fillIfNil(&dst.SemanticTokensProvider, src.SemanticTokensProvider)
	fillIfNil(&dst.MonikerProvider, src.MonikerProvider)
	fillIfNil(&dst.TypeHierarchyProvider, src.TypeHierarchyProvider)
	fillIfNil(&dst.InlayHintProvider, src.InlayHintProvider)
	fillIfNil(&dst.InlineValueProvider, src.InlineValueProvider)
	fillIfNil(&dst.DiagnosticProvider, src.DiagnosticProvider)
	fillIfNil(&dst.WorkspaceSymbolProvider, src.WorkspaceSymbolProvider)
	fillIfNil(&dst.ExecuteCommandProvider, src.ExecuteCommandProvider)
	fillIfNil(&dst.Workspace, src.Workspace)
}

func fillIfNil[T any](dst **T, src *T) {
	if *dst == nil {
		*dst = src
	}
}

func (s *Server) registerMethod(d *jsonrpc.Dispatcher, method string, handler jsonrpc.MethodHandler) {
	d.RegisterMethod(method, s.wrapMethod(method, handler))
}

func (s *Server) registerNotification(d *jsonrpc.Dispatcher, method string, handler jsonrpc.NotificationHandler) {
	d.RegisterNotification(method, s.wrapNotification(method, handler))
}

// registerIf registers a method handler only if the server handler implements the interface.
func registerIf[H, P, R any](d *jsonrpc.Dispatcher, s *Server, method string, fn func(H, context.Context, *P) (R, error)) {
	if h, ok := s.handler.(H); ok {
		s.registerMethod(d, method, typedHandler(h, fn))
	}
}

// typedHandler creates a MethodHandler from a typed handler method.
func typedHandler[H any, P any, R any](h H, fn func(H, context.Context, *P) (R, error)) jsonrpc.MethodHandler {
	return func(ctx context.Context, params json.RawMessage) (any, error) {
		var p P
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, err.Error())
		}
		return fn(h, ctx, &p)
	}
}

// notifHandler creates a NotificationHandler from a typed handler method.
func notifHandler[H any, P any](h H, fn func(H, context.Context, *P) error) jsonrpc.NotificationHandler {
	return func(ctx context.Context, params json.RawMessage) error {
		var p P
		if err := json.Unmarshal(params, &p); err != nil {
			return err
		}
		return fn(h, ctx, &p)
	}
}

// logMethod wraps a MethodHandler with logging for dispatch, duration, and errors.
func (s *Server) logMethod(method string, handler jsonrpc.MethodHandler) jsonrpc.MethodHandler {
	if s.logger == nil {
		return handler
	}
	return func(ctx context.Context, params json.RawMessage) (any, error) {
		start := time.Now()
		result, err := handler(ctx, params)
		duration := time.Since(start)
		if err != nil {
			s.logger.Error("method error", "method", method, "duration", duration, "error", err)
		} else {
			s.logger.Debug("method handled", "method", method, "duration", duration)
		}
		return result, err
	}
}

// logNotification wraps a NotificationHandler with logging.
func (s *Server) logNotification(method string, handler jsonrpc.NotificationHandler) jsonrpc.NotificationHandler {
	if s.logger == nil {
		return handler
	}
	return func(ctx context.Context, params json.RawMessage) error {
		start := time.Now()
		err := handler(ctx, params)
		duration := time.Since(start)
		if err != nil && !errors.Is(err, jsonrpc.ErrExit) {
			s.logger.Error("notification error", "method", method, "duration", duration, "error", err)
		} else {
			s.logger.Debug("notification handled", "method", method, "duration", duration)
		}
		return err
	}
}
