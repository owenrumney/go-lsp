package document

import (
	"errors"
	"testing"

	"github.com/owenrumney/go-lsp/lsp"
)

func TestOffsetAtAndPositionAtUseUTF16(t *testing.T) {
	doc := newDocument(lsp.TextDocumentItem{
		URI:        "file:///test.txt",
		LanguageID: "txt",
		Version:    1,
		Text:       "a😀b\néx",
	})

	tests := []struct {
		name   string
		pos    lsp.Position
		offset int
	}{
		{name: "start", pos: lsp.Position{Line: 0, Character: 0}, offset: 0},
		{name: "after ascii", pos: lsp.Position{Line: 0, Character: 1}, offset: 1},
		{name: "after emoji", pos: lsp.Position{Line: 0, Character: 3}, offset: 5},
		{name: "after b", pos: lsp.Position{Line: 0, Character: 4}, offset: 6},
		{name: "second line accented", pos: lsp.Position{Line: 1, Character: 1}, offset: 9},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			offset, err := doc.OffsetAt(tt.pos)
			if err != nil {
				t.Fatalf("OffsetAt returned error: %v", err)
			}
			if offset != tt.offset {
				t.Fatalf("OffsetAt = %d, want %d", offset, tt.offset)
			}

			pos, err := doc.PositionAt(tt.offset)
			if err != nil {
				t.Fatalf("PositionAt returned error: %v", err)
			}
			if pos != tt.pos {
				t.Fatalf("PositionAt = %+v, want %+v", pos, tt.pos)
			}
		})
	}
}

func TestOffsetAtRoundsForwardInsideSurrogatePair(t *testing.T) {
	doc := newDocument(lsp.TextDocumentItem{Text: "😀"})
	offset, err := doc.OffsetAt(lsp.Position{Line: 0, Character: 1})
	if err != nil {
		t.Fatalf("OffsetAt returned error: %v", err)
	}
	if offset != len("😀") {
		t.Fatalf("OffsetAt = %d, want %d (next code point boundary)", offset, len("😀"))
	}
}

func TestOffsetAtClampsCharacterBeyondLineLength(t *testing.T) {
	doc := newDocument(lsp.TextDocumentItem{Text: "one\r\ntwo"})
	offset, err := doc.OffsetAt(lsp.Position{Line: 0, Character: 99})
	if err != nil {
		t.Fatalf("OffsetAt returned error: %v", err)
	}
	if offset != 3 {
		t.Fatalf("OffsetAt = %d, want 3 (visible end of line, before \\r)", offset)
	}
}

func TestPositionAtRejectsInsideUTF8Sequence(t *testing.T) {
	doc := newDocument(lsp.TextDocumentItem{Text: "é"})
	if _, err := doc.PositionAt(1); !errors.Is(err, ErrInvalidPosition) {
		t.Fatalf("PositionAt error = %v, want ErrInvalidPosition", err)
	}
}

func TestApplyFullChange(t *testing.T) {
	doc := newDocument(lsp.TextDocumentItem{Version: 1, Text: "old"})
	err := doc.ApplyChange(lsp.TextDocumentContentChangeEvent{Text: "new\ntext"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Text() != "new\ntext" {
		t.Fatalf("text = %q", doc.Text())
	}
	if doc.Version() != 2 {
		t.Fatalf("version = %d", doc.Version())
	}
}

func TestApplyIncrementalInsertReplaceDelete(t *testing.T) {
	doc := newDocument(lsp.TextDocumentItem{Version: 1, Text: "hello world"})

	err := doc.ApplyChange(lsp.TextDocumentContentChangeEvent{
		Range: &lsp.Range{
			Start: lsp.Position{Line: 0, Character: 5},
			End:   lsp.Position{Line: 0, Character: 5},
		},
		Text: ",",
	}, 2)
	if err != nil {
		t.Fatal(err)
	}

	err = doc.ApplyChange(lsp.TextDocumentContentChangeEvent{
		Range: &lsp.Range{
			Start: lsp.Position{Line: 0, Character: 7},
			End:   lsp.Position{Line: 0, Character: 12},
		},
		Text: "gopher",
	}, 3)
	if err != nil {
		t.Fatal(err)
	}

	err = doc.ApplyChange(lsp.TextDocumentContentChangeEvent{
		Range: &lsp.Range{
			Start: lsp.Position{Line: 0, Character: 5},
			End:   lsp.Position{Line: 0, Character: 6},
		},
		Text: "",
	}, 4)
	if err != nil {
		t.Fatal(err)
	}

	if doc.Text() != "hello gopher" {
		t.Fatalf("text = %q", doc.Text())
	}
}

func TestApplyMultilineChangeWithCRLF(t *testing.T) {
	doc := newDocument(lsp.TextDocumentItem{Version: 1, Text: "one\r\ntwo\r\nthree"})

	err := doc.ApplyChange(lsp.TextDocumentContentChangeEvent{
		Range: &lsp.Range{
			Start: lsp.Position{Line: 0, Character: 3},
			End:   lsp.Position{Line: 2, Character: 5},
		},
		Text: "\n2",
	}, 2)
	if err != nil {
		t.Fatal(err)
	}

	if doc.Text() != "one\n2" {
		t.Fatalf("text = %q", doc.Text())
	}
}

func TestApplyInvalidRange(t *testing.T) {
	doc := newDocument(lsp.TextDocumentItem{Text: "abc"})
	err := doc.ApplyChange(lsp.TextDocumentContentChangeEvent{
		Range: &lsp.Range{
			Start: lsp.Position{Line: 0, Character: 2},
			End:   lsp.Position{Line: 0, Character: 1},
		},
		Text: "x",
	}, 1)
	if !errors.Is(err, ErrInvalidRange) {
		t.Fatalf("error = %v, want ErrInvalidRange", err)
	}
}

func TestApplyRejectsVersionRegression(t *testing.T) {
	doc := newDocument(lsp.TextDocumentItem{Version: 2, Text: "abc"})
	err := doc.ApplyChange(lsp.TextDocumentContentChangeEvent{Text: "x"}, 1)
	if !errors.Is(err, ErrVersionRegression) {
		t.Fatalf("error = %v, want ErrVersionRegression", err)
	}
}

func TestOffsetAtNeverSplitsCRLF(t *testing.T) {
	doc := newDocument(lsp.TextDocumentItem{Version: 1, Text: "one\r\ntwo"})

	for char, want := range map[int]int{3: 3, 4: 3, 99: 3} {
		offset, err := doc.OffsetAt(lsp.Position{Line: 0, Character: char})
		if err != nil {
			t.Fatal(err)
		}
		if offset != want {
			t.Fatalf("OffsetAt(char=%d) = %d, want %d", char, offset, want)
		}
	}

	err := doc.ApplyChange(lsp.TextDocumentContentChangeEvent{
		Range: &lsp.Range{Start: lsp.Position{Line: 0, Character: 4}, End: lsp.Position{Line: 0, Character: 99}},
		Text:  "X",
	}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Text() != "oneX\r\ntwo" {
		t.Fatalf("text = %q, want CRLF preserved", doc.Text())
	}
}

func TestPositionAtBetweenCRLFMapsToVisibleEnd(t *testing.T) {
	doc := newDocument(lsp.TextDocumentItem{Text: "one\r\ntwo"})
	pos, err := doc.PositionAt(4)
	if err != nil {
		t.Fatal(err)
	}
	if pos != (lsp.Position{Line: 0, Character: 3}) {
		t.Fatalf("PositionAt(4) = %+v, want {0 3}", pos)
	}
}

func TestApplyInvalidPositionKeepsBothErrors(t *testing.T) {
	doc := newDocument(lsp.TextDocumentItem{Text: "hello"})
	err := doc.ApplyChange(lsp.TextDocumentContentChangeEvent{
		Range: &lsp.Range{Start: lsp.Position{Line: 9}, End: lsp.Position{Line: 9}},
	}, 1)
	if !errors.Is(err, ErrInvalidRange) || !errors.Is(err, ErrInvalidPosition) {
		t.Fatalf("err = %v, want ErrInvalidRange and ErrInvalidPosition", err)
	}
}
