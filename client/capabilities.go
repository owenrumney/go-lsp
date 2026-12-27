package client

import "github.com/owenrumney/go-lsp/lsp"

// DefaultCapabilities declares what this package supports.
//
// dynamicRegistration is advertised only where Client actually honours a
// later client/registerCapability, since over-declaring makes a server
// withhold static capabilities and then register features the client ignores.
// Position encoding is UTF-16 only: it is the one encoding every server
// supports, and the document package implements no other.
func DefaultCapabilities() lsp.ClientCapabilities {
	return lsp.ClientCapabilities{
		General: &lsp.GeneralClientCapabilities{
			PositionEncodings: []lsp.PositionEncodingKind{lsp.PositionEncodingUTF16},
		},
		Workspace: &lsp.WorkspaceClientCapabilities{
			ApplyEdit:     new(true),
			Configuration: new(true),
			WorkspaceEdit: &lsp.WorkspaceEditClientCapabilities{
				DocumentChanges: new(true),
			},
			DidChangeConfiguration: dynamic(),
			DidChangeWatchedFiles:  dynamic(),
			ExecuteCommand:         dynamic(),
			WorkspaceFolders:       new(true),
		},
		TextDocument: &lsp.TextDocumentClientCapabilities{
			Synchronization: &lsp.TextDocumentSyncClientCapabilities{
				DynamicRegistration: new(true),
			},
			Completion: &lsp.CompletionClientCapabilities{
				DynamicRegistration: new(true),
			},
			Hover: &lsp.HoverClientCapabilities{
				DynamicRegistration: new(true),
				ContentFormat:       []lsp.MarkupKind{lsp.Markdown, lsp.PlainText},
			},
			Declaration:       &lsp.DeclarationClientCapabilities{DynamicRegistration: new(true)},
			Definition:        &lsp.DefinitionClientCapabilities{DynamicRegistration: new(true)},
			TypeDefinition:    &lsp.TypeDefinitionClientCapabilities{DynamicRegistration: new(true)},
			Implementation:    &lsp.ImplementationClientCapabilities{DynamicRegistration: new(true)},
			References:        dynamic(),
			DocumentHighlight: dynamic(),
			DocumentSymbol: &lsp.DocumentSymbolClientCapabilities{
				DynamicRegistration:               new(true),
				HierarchicalDocumentSymbolSupport: new(true),
			},
			CodeAction: &lsp.CodeActionClientCapabilities{
				DynamicRegistration: new(true),
				// Without this, servers answer with Command[] instead of CodeAction[].
				CodeActionLiteralSupport: &struct {
					CodeActionKind struct {
						ValueSet []lsp.CodeActionKind `json:"valueSet"`
					} `json:"codeActionKind"`
				}{
					CodeActionKind: struct {
						ValueSet []lsp.CodeActionKind `json:"valueSet"`
					}{ValueSet: []lsp.CodeActionKind{
						lsp.CodeActionQuickFix,
						lsp.CodeActionRefactor,
						lsp.CodeActionRefactorExtract,
						lsp.CodeActionRefactorInline,
						lsp.CodeActionRefactorRewrite,
						lsp.CodeActionSource,
						lsp.CodeActionSourceOrganizeImports,
					}},
				},
			},
			Rename: &lsp.RenameClientCapabilities{DynamicRegistration: new(true)},
			Diagnostic: &lsp.DiagnosticClientCapabilities{
				DynamicRegistration: new(true),
			},
			PublishDiagnostics: &lsp.PublishDiagnosticsClientCapabilities{
				RelatedInformation: new(true),
				VersionSupport:     new(true),
			},
		},
		Window: &lsp.WindowClientCapabilities{
			WorkDoneProgress: new(true),
		},
	}
}

func dynamic() *lsp.DynamicRegistrationCapability {
	return &lsp.DynamicRegistrationCapability{DynamicRegistration: new(true)}
}
