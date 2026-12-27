package client

import (
	"encoding/json"
	"slices"
	"strings"
	"sync"

	"github.com/owenrumney/go-lsp/lsp"
)

// registry tracks capabilities the server registered after initialize.
type registry struct {
	mu    sync.RWMutex
	byID  map[string]lsp.Registration
	order []string
}

// staticSupport maps methods to the capability that enables them. Providers
// that decode false to non-nil disabled options need Enabled, not a nil check.
var staticSupport = map[string]func(*lsp.ServerCapabilities) bool{
	"textDocument/didOpen":           func(c *lsp.ServerCapabilities) bool { return c.TextDocumentSync != nil },
	"textDocument/didChange":         func(c *lsp.ServerCapabilities) bool { return c.TextDocumentSync != nil },
	"textDocument/didClose":          func(c *lsp.ServerCapabilities) bool { return c.TextDocumentSync != nil },
	"textDocument/hover":             func(c *lsp.ServerCapabilities) bool { return c.HoverProvider != nil },
	"textDocument/completion":        func(c *lsp.ServerCapabilities) bool { return c.CompletionProvider != nil },
	"textDocument/definition":        func(c *lsp.ServerCapabilities) bool { return c.DefinitionProvider != nil },
	"textDocument/declaration":       func(c *lsp.ServerCapabilities) bool { return c.DeclarationProvider != nil },
	"textDocument/typeDefinition":    func(c *lsp.ServerCapabilities) bool { return c.TypeDefinitionProvider != nil },
	"textDocument/implementation":    func(c *lsp.ServerCapabilities) bool { return c.ImplementationProvider != nil },
	"textDocument/references":        func(c *lsp.ServerCapabilities) bool { return c.ReferencesProvider != nil },
	"textDocument/documentSymbol":    func(c *lsp.ServerCapabilities) bool { return c.DocumentSymbolProvider.Enabled() },
	"textDocument/codeAction":        func(c *lsp.ServerCapabilities) bool { return c.CodeActionProvider.Enabled() },
	"textDocument/formatting":        func(c *lsp.ServerCapabilities) bool { return c.DocumentFormattingProvider != nil },
	"textDocument/rangeFormatting":   func(c *lsp.ServerCapabilities) bool { return c.DocumentRangeFormattingProvider != nil },
	"textDocument/rename":            func(c *lsp.ServerCapabilities) bool { return c.RenameProvider.Enabled() },
	"textDocument/signatureHelp":     func(c *lsp.ServerCapabilities) bool { return c.SignatureHelpProvider != nil },
	"textDocument/documentHighlight": func(c *lsp.ServerCapabilities) bool { return c.DocumentHighlightProvider != nil },
	"textDocument/inlayHint":         func(c *lsp.ServerCapabilities) bool { return c.InlayHintProvider.Enabled() },
	"textDocument/diagnostic":        func(c *lsp.ServerCapabilities) bool { return c.DiagnosticProvider != nil },
	"workspace/symbol":               func(c *lsp.ServerCapabilities) bool { return c.WorkspaceSymbolProvider.Enabled() },
	"workspace/executeCommand":       func(c *lsp.ServerCapabilities) bool { return c.ExecuteCommandProvider != nil },
}

func newRegistry() *registry {
	return &registry{byID: make(map[string]lsp.Registration)}
}

// Registrations returns the dynamic registrations currently in force for a
// method, in registration order.
func (c *Client) Registrations(method string) []lsp.Registration {
	return c.registry.forMethod(method)
}

// Supports reports whether the server can answer method for uri, considering
// both the capabilities from initialize and anything registered since.
//
// A uri of "" skips document selector matching. Methods outside the set
// covered by this package's typed wrappers are judged on dynamic
// registrations alone, so inspect Capabilities directly for those.
func (c *Client) Supports(method string, uri lsp.DocumentURI, languageID string) bool {
	if c.staticallySupports(method) {
		return true
	}
	for _, reg := range c.registry.forMethod(method) {
		if registrationMatches(reg, uri, languageID) {
			return true
		}
	}
	return false
}

func (r *registry) register(regs []lsp.Registration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, reg := range regs {
		if _, seen := r.byID[reg.ID]; !seen {
			r.order = append(r.order, reg.ID)
		}
		r.byID[reg.ID] = reg
	}
}

func (r *registry) unregister(unregs []lsp.Unregistration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, unreg := range unregs {
		if _, ok := r.byID[unreg.ID]; !ok {
			continue
		}
		delete(r.byID, unreg.ID)
		r.order = slices.DeleteFunc(r.order, func(id string) bool { return id == unreg.ID })
	}
}

func (r *registry) forMethod(method string) []lsp.Registration {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var out []lsp.Registration
	for _, id := range r.order {
		if reg := r.byID[id]; reg.Method == method {
			out = append(out, reg)
		}
	}
	return out
}

func registrationMatches(reg lsp.Registration, uri lsp.DocumentURI, languageID string) bool {
	if uri == "" || len(reg.RegisterOptions) == 0 {
		return true
	}

	var opts lsp.TextDocumentRegistrationOptions
	if err := json.Unmarshal(reg.RegisterOptions, &opts); err != nil {
		return true
	}
	if opts.DocumentSelector == nil || len(*opts.DocumentSelector) == 0 {
		return true
	}

	for _, filter := range *opts.DocumentSelector {
		if filterMatches(filter, uri, languageID) {
			return true
		}
	}
	return false
}

// filterMatches implements the subset of document filters this package needs.
// Pattern is compared on suffix only; full glob support is not attempted.
func filterMatches(filter lsp.DocumentFilter, uri lsp.DocumentURI, languageID string) bool {
	if filter.Language != "" && filter.Language != languageID {
		return false
	}
	if filter.Scheme != "" && !strings.HasPrefix(string(uri), filter.Scheme+":") {
		return false
	}
	if filter.Pattern != "" {
		ext := strings.TrimPrefix(filter.Pattern, "**/*")
		if strings.HasPrefix(ext, ".") && !suffixMatches(string(uri), ext) {
			return false
		}
	}
	return true
}

// suffixMatches handles a single trailing brace group, as in ".{ts,tsx}".
func suffixMatches(uri, ext string) bool {
	open := strings.IndexByte(ext, '{')
	if open < 0 || !strings.HasSuffix(ext, "}") {
		return strings.HasSuffix(uri, ext)
	}
	prefix := ext[:open]
	for _, alt := range strings.Split(ext[open+1:len(ext)-1], ",") {
		if strings.HasSuffix(uri, prefix+strings.TrimSpace(alt)) {
			return true
		}
	}
	return false
}

func (c *Client) staticallySupports(method string) bool {
	supported, ok := staticSupport[method]
	return ok && supported(&c.caps)
}
