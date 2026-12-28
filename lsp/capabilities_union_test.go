package lsp

import (
	"encoding/json"
	"strings"
	"testing"
)

// goplsCapabilities is the shape gopls v0.23.0 actually sends. Every union arm
// here broke parsing before the unmarshallers in capabilities_union.go.
const goplsCapabilities = `{
  "codeActionProvider": true,
  "renameProvider": true,
  "hoverProvider": true,
  "definitionProvider": true,
  "documentSymbolProvider": true,
  "workspaceSymbolProvider": true,
  "inlayHintProvider": true,
  "foldingRangeProvider": {"workDoneProgress": true},
  "semanticTokensProvider": {
    "legend": {"tokenTypes": ["keyword"], "tokenModifiers": []},
    "full": true,
    "range": true
  },
  "workspace": {
    "workspaceFolders": {"supported": true, "changeNotifications": "workspace/didChangeWorkspaceFolders"}
  }
}`

func TestServerCapabilitiesAcceptsGoplsUnions(t *testing.T) {
	var caps ServerCapabilities
	if err := json.Unmarshal([]byte(goplsCapabilities), &caps); err != nil {
		t.Fatalf("unmarshalling gopls capabilities: %v", err)
	}

	if !caps.CodeActionProvider.Enabled() {
		t.Error(`codeActionProvider: true should be enabled`)
	}
	if !caps.RenameProvider.Enabled() {
		t.Error(`renameProvider: true should be enabled`)
	}
	if !caps.InlayHintProvider.Enabled() {
		t.Error(`inlayHintProvider: true should be enabled`)
	}
	if caps.HoverProvider == nil || !*caps.HoverProvider {
		t.Error(`hoverProvider: true should be set`)
	}
	if caps.FoldingRangeProvider == nil || !*caps.FoldingRangeProvider {
		t.Error("an options object on a bool provider should read as true")
	}
	if caps.SemanticTokensProvider == nil {
		t.Fatal("semanticTokensProvider missing")
	}
	if caps.SemanticTokensProvider.Full == nil {
		t.Error(`semanticTokens full: true should become empty options`)
	}
	if caps.SemanticTokensProvider.Range == nil || !*caps.SemanticTokensProvider.Range {
		t.Error("semanticTokens range: true should be set")
	}
	if len(caps.SemanticTokensProvider.Legend.TokenTypes) != 1 {
		t.Error("the legend was dropped while coercing the unions around it")
	}

	folders := caps.Workspace.WorkspaceFolders
	if folders == nil {
		t.Fatal("workspaceFolders missing")
	}
	if folders.ChangeNotifications == nil || !*folders.ChangeNotifications {
		t.Error("a changeNotifications string should read as true")
	}
	if folders.ChangeNotificationsID != "workspace/didChangeWorkspaceFolders" {
		t.Errorf("ChangeNotificationsID = %q, want the registration ID", folders.ChangeNotificationsID)
	}
}

func TestServerCapabilitiesNumericTextDocumentSync(t *testing.T) {
	var caps ServerCapabilities
	if err := json.Unmarshal([]byte(`{"textDocumentSync":2}`), &caps); err != nil {
		t.Fatal(err)
	}
	sync := caps.TextDocumentSync
	if sync == nil || sync.Change != SyncIncremental || sync.OpenClose == nil || !*sync.OpenClose {
		t.Fatalf("textDocumentSync = %+v, want incremental open/close sync", sync)
	}
	if sync.Save == nil || sync.Save.IncludeText == nil || *sync.Save.IncludeText {
		t.Errorf("save = %+v, want save without text", sync.Save)
	}
}

func TestServerCapabilitiesSyncNoneIsUnsupported(t *testing.T) {
	var caps ServerCapabilities
	if err := json.Unmarshal([]byte(`{"textDocumentSync":0}`), &caps); err != nil {
		t.Fatal(err)
	}
	if caps.TextDocumentSync != nil {
		t.Error("textDocumentSync: 0 should be nil")
	}
}

func TestServerCapabilitiesUnknownSyncKindIsUnsupported(t *testing.T) {
	for _, kind := range []string{"-1", "3", "42"} {
		t.Run(kind, func(t *testing.T) {
			var caps ServerCapabilities
			if err := json.Unmarshal([]byte(`{"textDocumentSync":`+kind+`}`), &caps); err != nil {
				t.Fatal(err)
			}
			if caps.TextDocumentSync != nil {
				t.Errorf("textDocumentSync = %+v, want nil", caps.TextDocumentSync)
			}
		})
	}
}

func TestServerCapabilitiesSyncSaveUnion(t *testing.T) {
	tests := []struct {
		name, save            string
		wantSave, wantContent bool
	}{
		{"true", `true`, true, false},
		{"false", `false`, false, false},
		{"null", `null`, false, false},
		{"options", `{"includeText":true}`, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var caps ServerCapabilities
			body := `{"textDocumentSync":{"openClose":true,"change":2,"save":` + tt.save + `}}`
			if err := json.Unmarshal([]byte(body), &caps); err != nil {
				t.Fatal(err)
			}
			sync := caps.TextDocumentSync
			if sync == nil || sync.Change != SyncIncremental || sync.OpenClose == nil || !*sync.OpenClose {
				t.Fatalf("textDocumentSync = %+v, want incremental open/close sync", sync)
			}
			if got := sync.Save != nil; got != tt.wantSave {
				t.Fatalf("save set = %v, want %v", got, tt.wantSave)
			}
			if got := sync.Save != nil && sync.Save.IncludeText != nil && *sync.Save.IncludeText; got != tt.wantContent {
				t.Errorf("includeText = %v, want %v", got, tt.wantContent)
			}
		})
	}
}

func TestServerCapabilitiesInvalidSyncNamesField(t *testing.T) {
	var caps ServerCapabilities
	err := json.Unmarshal([]byte(`{"textDocumentSync":true}`), &caps)
	if err == nil || !strings.Contains(err.Error(), "textDocumentSync: ") {
		t.Errorf("error = %v, want it to name textDocumentSync", err)
	}
}

func TestServerCapabilitiesFalseMeansUnsupported(t *testing.T) {
	const body = `{
	  "codeActionProvider": false,
	  "hoverProvider": false,
	  "semanticTokensProvider": {"legend": {"tokenTypes": [], "tokenModifiers": []}, "full": false, "range": false}
	}`

	var caps ServerCapabilities
	if err := json.Unmarshal([]byte(body), &caps); err != nil {
		t.Fatal(err)
	}

	if caps.CodeActionProvider.Enabled() {
		t.Error("codeActionProvider: false must not be enabled")
	}
	if caps.HoverProvider != nil {
		t.Error("hoverProvider: false should be nil, so nil and false checks agree")
	}
	if caps.SemanticTokensProvider.Full != nil {
		t.Error("semanticTokens full: false should be nil")
	}
	if caps.SemanticTokensProvider.Range != nil {
		t.Error("semanticTokens range: false should be nil")
	}

	var requests SemanticTokensRequestsCapabilities
	if err := json.Unmarshal([]byte(`{"range": false}`), &requests); err != nil {
		t.Fatal(err)
	}
	if requests.Range != nil {
		t.Error("requests range: false should be nil")
	}
}
