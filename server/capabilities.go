package server

import "github.com/owenrumney/go-lsp/lsp"

var enabled = true

func buildCapabilities(handler any) lsp.ServerCapabilities {
	caps := lsp.ServerCapabilities{
		TextDocumentSync: ifImplements[TextDocumentSyncHandler](handler, textDocumentSyncOptions(handler)),
		CompletionProvider: ifImplements[CompletionHandler](handler, &lsp.CompletionOptions{
			ResolveProvider: ifImplements[CompletionResolveHandler](handler, &enabled),
		}),
		HoverProvider:             ifImplements[HoverHandler](handler, &enabled),
		SignatureHelpProvider:     ifImplements[SignatureHelpHandler](handler, &lsp.SignatureHelpOptions{}),
		DeclarationProvider:       ifEither[DeclarationHandler, DeclarationLinkHandler](handler, &enabled),
		DefinitionProvider:        ifEither[DefinitionHandler, DefinitionLinkHandler](handler, &enabled),
		TypeDefinitionProvider:    ifEither[TypeDefinitionHandler, TypeDefinitionLinkHandler](handler, &enabled),
		ImplementationProvider:    ifEither[ImplementationHandler, ImplementationLinkHandler](handler, &enabled),
		ReferencesProvider:        ifImplements[ReferencesHandler](handler, &enabled),
		DocumentHighlightProvider: ifImplements[DocumentHighlightHandler](handler, &enabled),
		DocumentSymbolProvider:    ifImplements[DocumentSymbolHandler](handler, &lsp.DocumentSymbolOptions{}),
		CodeActionProvider: ifImplements[CodeActionHandler](handler, &lsp.CodeActionOptions{
			ResolveProvider: ifImplements[CodeActionResolveHandler](handler, &enabled),
		}),
		CodeLensProvider: ifImplements[CodeLensHandler](handler, &lsp.CodeLensOptions{
			ResolveProvider: ifImplements[CodeLensResolveHandler](handler, &enabled),
		}),
		DocumentLinkProvider: ifImplements[DocumentLinkHandler](handler, &lsp.DocumentLinkOptions{
			ResolveProvider: ifImplements[DocumentLinkResolveHandler](handler, &enabled),
		}),
		ColorProvider:                   ifImplements[DocumentColorHandler](handler, &enabled),
		DocumentFormattingProvider:      ifImplements[DocumentFormattingHandler](handler, &enabled),
		DocumentRangeFormattingProvider: ifImplements[DocumentRangeFormattingHandler](handler, &enabled),
		RenameProvider: ifImplements[RenameHandler](handler, &lsp.RenameOptions{
			PrepareProvider: ifImplements[PrepareRenameHandler](handler, &enabled),
		}),
		FoldingRangeProvider:       ifImplements[FoldingRangeHandler](handler, &enabled),
		SelectionRangeProvider:     ifImplements[SelectionRangeHandler](handler, &enabled),
		LinkedEditingRangeProvider: ifImplements[LinkedEditingRangeHandler](handler, &enabled),
		CallHierarchyProvider:      ifImplements[CallHierarchyHandler](handler, &enabled),
		MonikerProvider:            ifImplements[MonikerHandler](handler, &enabled),
		TypeHierarchyProvider:      ifImplements[TypeHierarchyHandler](handler, &enabled),
		InlayHintProvider: ifImplements[InlayHintHandler](handler, &lsp.InlayHintOptions{
			ResolveProvider: ifImplements[InlayHintResolveHandler](handler, &enabled),
		}),
		InlineValueProvider: ifImplements[InlineValueHandler](handler, &enabled),
		DiagnosticProvider: ifImplements[DocumentDiagnosticHandler](handler, &lsp.DiagnosticOptions{
			WorkspaceDiagnostics: implements[WorkspaceDiagnosticHandler](handler),
		}),
		WorkspaceSymbolProvider: ifEither[WorkspaceSymbolHandler, WorkspaceSymbolsHandler](handler, &lsp.WorkspaceSymbolOptions{
			ResolveProvider: ifImplements[WorkspaceSymbolResolveHandler](handler, &enabled),
		}),
		ExecuteCommandProvider: ifImplements[ExecuteCommandHandler](handler, &lsp.ExecuteCommandOptions{}),
		Workspace:              workspaceCapabilities(handler),
	}

	if hasSemanticTokensHandler(handler) {
		caps.SemanticTokensProvider = buildSemanticTokensOptions(handler, nil)
	}

	return caps
}

// workspaceCapabilities returns nil when the handler supports none of them.
func workspaceCapabilities(handler any) *lsp.ServerWorkspaceCapabilities {
	caps := lsp.ServerWorkspaceCapabilities{
		FileOperations: fileOperationCapabilities(handler),
		WorkspaceFolders: ifImplements[WorkspaceFoldersHandler](handler, &lsp.WorkspaceFoldersServerCapabilities{
			Supported:           &enabled,
			ChangeNotifications: &enabled,
		}),
	}
	if caps == (lsp.ServerWorkspaceCapabilities{}) {
		return nil
	}
	return &caps
}

// fileOperationCapabilities returns nil when the handler supports none of them.
func fileOperationCapabilities(handler any) *lsp.FileOperationOptions {
	allFiles := fileOperationRegistrationOptions(nil)
	ops := lsp.FileOperationOptions{
		WillCreate: ifImplements[WillCreateFilesHandler](handler, &allFiles),
		WillRename: ifImplements[WillRenameFilesHandler](handler, &allFiles),
		WillDelete: ifImplements[WillDeleteFilesHandler](handler, &allFiles),
		DidCreate:  ifImplements[DidCreateFilesHandler](handler, &allFiles),
		DidRename:  ifImplements[DidRenameFilesHandler](handler, &allFiles),
		DidDelete:  ifImplements[DidDeleteFilesHandler](handler, &allFiles),
	}
	if ops == (lsp.FileOperationOptions{}) {
		return nil
	}
	return &ops
}

// textDocumentSyncOptions advertises incremental open/close sync plus any
// save hooks the handler implements.
func textDocumentSyncOptions(handler any) *lsp.TextDocumentSyncOptions {
	opts := &lsp.TextDocumentSyncOptions{
		OpenClose: &enabled,
		Change:    lsp.SyncIncremental,
	}
	if _, ok := handler.(TextDocumentSaveHandler); ok {
		opts.Save = &lsp.SaveOptions{IncludeText: &enabled}
	}
	if _, ok := handler.(TextDocumentWillSaveHandler); ok {
		opts.WillSave = &enabled
	}
	if _, ok := handler.(TextDocumentWillSaveWaitUntilHandler); ok {
		opts.WillSaveWaitUntil = &enabled
	}
	return opts
}

func implements[H any](handler any) bool {
	_, ok := handler.(H)
	return ok
}

// ifImplements returns v when handler implements H, and nil otherwise.
func ifImplements[H, T any](handler any, v *T) *T {
	if implements[H](handler) {
		return v
	}
	return nil
}

// ifEither returns v when handler implements A or B, and nil otherwise.
func ifEither[A, B, T any](handler any, v *T) *T {
	if implements[A](handler) || implements[B](handler) {
		return v
	}
	return nil
}

func applyCapabilityOptions(caps *lsp.ServerCapabilities, handler any, opts CapabilityOptions) {
	if opts.PositionEncoding != nil {
		caps.PositionEncoding = opts.PositionEncoding
	}

	applyCompletionOptions(caps, handler, opts.Completion)
	applyCodeActionOptions(caps, handler, opts.CodeAction)
	applyFileOperationFilters(caps, opts.FileOperationFilters)

	if caps.SignatureHelpProvider != nil && opts.SignatureHelp != nil {
		signatureHelp := *opts.SignatureHelp
		caps.SignatureHelpProvider = &signatureHelp
	}

	if caps.ExecuteCommandProvider != nil && opts.ExecuteCommand != nil {
		executeCommand := *opts.ExecuteCommand
		caps.ExecuteCommandProvider = &executeCommand
	}

	if hasSemanticTokensHandler(handler) && opts.SemanticTokens != nil {
		caps.SemanticTokensProvider = buildSemanticTokensOptions(handler, opts.SemanticTokens)
	}

	if opts.OnTypeFormatting != nil {
		onType := *opts.OnTypeFormatting
		caps.DocumentOnTypeFormattingProvider = ifImplements[DocumentOnTypeFormattingHandler](handler, &onType)
	}

	if opts.NotebookSync != nil {
		notebook := *opts.NotebookSync
		caps.NotebookDocumentSync = ifImplements[NotebookDocumentSyncHandler](handler, &notebook)
	}
}

func applyCompletionOptions(caps *lsp.ServerCapabilities, handler any, opts *lsp.CompletionOptions) {
	if caps.CompletionProvider == nil || opts == nil {
		return
	}
	completion := *opts
	if implements[CompletionResolveHandler](handler) {
		completion.ResolveProvider = &enabled
	}
	caps.CompletionProvider = &completion
}

func applyCodeActionOptions(caps *lsp.ServerCapabilities, handler any, opts *lsp.CodeActionOptions) {
	if caps.CodeActionProvider == nil || opts == nil {
		return
	}
	codeAction := *opts
	if implements[CodeActionResolveHandler](handler) {
		codeAction.ResolveProvider = &enabled
	}
	caps.CodeActionProvider = &codeAction
}

func applyFileOperationFilters(caps *lsp.ServerCapabilities, filters []lsp.FileOperationFilter) {
	if len(filters) == 0 || caps.Workspace == nil || caps.Workspace.FileOperations == nil {
		return
	}
	reg := fileOperationRegistrationOptions(filters)
	fileOps := caps.Workspace.FileOperations
	for _, op := range []**lsp.FileOperationRegistrationOptions{
		&fileOps.WillCreate, &fileOps.WillRename, &fileOps.WillDelete,
		&fileOps.DidCreate, &fileOps.DidRename, &fileOps.DidDelete,
	} {
		if *op != nil {
			*op = &reg
		}
	}
}

func hasSemanticTokensHandler(handler any) bool {
	if _, ok := handler.(SemanticTokensFullHandler); ok {
		return true
	}
	if _, ok := handler.(SemanticTokensDeltaHandler); ok {
		return true
	}
	if _, ok := handler.(SemanticTokensRangeHandler); ok {
		return true
	}
	return false
}

func buildSemanticTokensOptions(handler any, configured *lsp.SemanticTokensOptions) *lsp.SemanticTokensOptions {
	opts := &lsp.SemanticTokensOptions{}
	if configured != nil {
		copied := *configured
		opts = &copied
	}
	if _, ok := handler.(SemanticTokensFullHandler); ok {
		if opts.Full == nil {
			opts.Full = &lsp.SemanticTokensFull{}
		}
	}
	if _, ok := handler.(SemanticTokensDeltaHandler); ok {
		if opts.Full == nil {
			opts.Full = &lsp.SemanticTokensFull{}
		}
		opts.Full.Delta = &enabled
	}
	if _, ok := handler.(SemanticTokensRangeHandler); ok {
		opts.Range = &enabled
	}
	return opts
}

func fileOperationRegistrationOptions(filters []lsp.FileOperationFilter) lsp.FileOperationRegistrationOptions {
	if len(filters) == 0 {
		filters = []lsp.FileOperationFilter{{Pattern: lsp.FileOperationPattern{Glob: "**/*"}}}
	}
	return lsp.FileOperationRegistrationOptions{
		Filters: append([]lsp.FileOperationFilter(nil), filters...),
	}
}
