package lsp

import (
	"encoding/json"
	"fmt"
)

// UnmarshalJSON accepts numeric textDocumentSync kinds. It also tolerates
// servers that send an options object where this struct types a provider
// as a bool.
//
// The spec types these as `boolean | XOptions`. Fields typed here as options
// handle the union themselves through their own UnmarshalJSON and Enabled;
// the bool-typed fields cannot, so an options object is coerced to true and
// its contents discarded. A literal false decodes to nil, so a nil check and
// a false check agree.
func (c *ServerCapabilities) UnmarshalJSON(data []byte) error {
	type plain ServerCapabilities

	var shadow struct {
		plain
		TextDocumentSync                json.RawMessage `json:"textDocumentSync,omitempty"`
		HoverProvider                   json.RawMessage `json:"hoverProvider,omitempty"`
		DeclarationProvider             json.RawMessage `json:"declarationProvider,omitempty"`
		DefinitionProvider              json.RawMessage `json:"definitionProvider,omitempty"`
		TypeDefinitionProvider          json.RawMessage `json:"typeDefinitionProvider,omitempty"`
		ImplementationProvider          json.RawMessage `json:"implementationProvider,omitempty"`
		ReferencesProvider              json.RawMessage `json:"referencesProvider,omitempty"`
		DocumentHighlightProvider       json.RawMessage `json:"documentHighlightProvider,omitempty"`
		ColorProvider                   json.RawMessage `json:"colorProvider,omitempty"`
		DocumentFormattingProvider      json.RawMessage `json:"documentFormattingProvider,omitempty"`
		DocumentRangeFormattingProvider json.RawMessage `json:"documentRangeFormattingProvider,omitempty"`
		FoldingRangeProvider            json.RawMessage `json:"foldingRangeProvider,omitempty"`
		SelectionRangeProvider          json.RawMessage `json:"selectionRangeProvider,omitempty"`
		LinkedEditingRangeProvider      json.RawMessage `json:"linkedEditingRangeProvider,omitempty"`
		CallHierarchyProvider           json.RawMessage `json:"callHierarchyProvider,omitempty"`
		MonikerProvider                 json.RawMessage `json:"monikerProvider,omitempty"`
		TypeHierarchyProvider           json.RawMessage `json:"typeHierarchyProvider,omitempty"`
		InlineValueProvider             json.RawMessage `json:"inlineValueProvider,omitempty"`
	}

	if err := json.Unmarshal(data, &shadow); err != nil {
		return err
	}
	sync, err := textDocumentSyncFromJSON(shadow.TextDocumentSync)
	if err != nil {
		return fmt.Errorf("textDocumentSync: %w", err)
	}
	*c = ServerCapabilities(shadow.plain)

	c.TextDocumentSync = sync
	c.HoverProvider = providerBool(shadow.HoverProvider)
	c.DeclarationProvider = providerBool(shadow.DeclarationProvider)
	c.DefinitionProvider = providerBool(shadow.DefinitionProvider)
	c.TypeDefinitionProvider = providerBool(shadow.TypeDefinitionProvider)
	c.ImplementationProvider = providerBool(shadow.ImplementationProvider)
	c.ReferencesProvider = providerBool(shadow.ReferencesProvider)
	c.DocumentHighlightProvider = providerBool(shadow.DocumentHighlightProvider)
	c.ColorProvider = providerBool(shadow.ColorProvider)
	c.DocumentFormattingProvider = providerBool(shadow.DocumentFormattingProvider)
	c.DocumentRangeFormattingProvider = providerBool(shadow.DocumentRangeFormattingProvider)
	c.FoldingRangeProvider = providerBool(shadow.FoldingRangeProvider)
	c.SelectionRangeProvider = providerBool(shadow.SelectionRangeProvider)
	c.LinkedEditingRangeProvider = providerBool(shadow.LinkedEditingRangeProvider)
	c.CallHierarchyProvider = providerBool(shadow.CallHierarchyProvider)
	c.MonikerProvider = providerBool(shadow.MonikerProvider)
	c.TypeHierarchyProvider = providerBool(shadow.TypeHierarchyProvider)
	c.InlineValueProvider = providerBool(shadow.InlineValueProvider)

	return nil
}

func isNull(raw json.RawMessage) bool {
	return len(raw) == 0 || string(raw) == "null"
}

// textDocumentSyncFromJSON reads TextDocumentSyncOptions | TextDocumentSyncKind.
// Pyright and typescript-language-server send the numeric form.
func textDocumentSyncFromJSON(raw json.RawMessage) (*TextDocumentSyncOptions, error) {
	if isNull(raw) {
		return nil, nil
	}

	var kind TextDocumentSyncKind
	if err := json.Unmarshal(raw, &kind); err == nil {
		// Client.Supports treats a non-nil field as support, so SyncNone and
		// kinds the spec does not define decode to nil.
		if kind != SyncFull && kind != SyncIncremental {
			return nil, nil
		}
		// Like the VS Code client, open and close documents and send
		// save notifications without the document text.
		openClose, includeText := true, false
		return &TextDocumentSyncOptions{
			OpenClose: &openClose,
			Change:    kind,
			Save:      &SaveOptions{IncludeText: &includeText},
		}, nil
	}

	var opts TextDocumentSyncOptions
	if err := json.Unmarshal(raw, &opts); err != nil {
		return nil, err
	}
	return &opts, nil
}

func providerBool(raw json.RawMessage) *bool {
	if isNull(raw) {
		return nil
	}

	var b bool
	if err := json.Unmarshal(raw, &b); err == nil {
		if !b {
			return nil
		}
		return &b
	}

	provided := true
	return &provided
}

// optionsFromJSON reads `boolean | options`. true yields empty options and
// false yields nil, so unsupported reads the same as absent.
func optionsFromJSON[T any](raw json.RawMessage) (*T, error) {
	if isNull(raw) {
		return nil, nil
	}

	var b bool
	if err := json.Unmarshal(raw, &b); err == nil {
		if !b {
			return nil, nil
		}
		return new(T), nil
	}

	var opts T
	if err := json.Unmarshal(raw, &opts); err != nil {
		return nil, err
	}
	return &opts, nil
}

// decodeBoolOr reads `boolean | options`. disabled must point into opts; it
// records a literal false.
func decodeBoolOr[T any](data []byte, opts *T, disabled *bool) error {
	var b bool
	if err := json.Unmarshal(data, &b); err == nil {
		var zero T
		*opts = zero
		*disabled = !b
		return nil
	}
	return json.Unmarshal(data, opts)
}

func encodeFalseOr[T any](opts T, disabled bool) ([]byte, error) {
	if disabled {
		return []byte("false"), nil
	}
	return json.Marshal(opts)
}
