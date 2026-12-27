package server

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/owenrumney/go-lsp/internal/debugui"
)

// ErrDebugTraceUnavailable is returned when trace export is requested without
// either WithDebugCapture or WithDebugUI being enabled.
var ErrDebugTraceUnavailable = errors.New("debug trace unavailable")

// ErrInvalidDebugTracePath is returned when the trace destination is not a
// writable regular file path.
var ErrInvalidDebugTracePath = errors.New("invalid debug trace path")

// TraceExportOptions controls how a debug trace is exported.
type TraceExportOptions struct {
	// RedactDocumentText replaces LSP text payload fields such as text and
	// newText with a placeholder.
	RedactDocumentText bool

	// RedactFilePaths replaces file:// URIs and absolute-looking paths with a
	// placeholder.
	RedactFilePaths bool

	// RedactLogs omits captured log entries from the trace.
	RedactLogs bool

	// Pretty formats the exported JSON with indentation.
	Pretty bool
}

// ExportDebugTrace returns a JSON snapshot of the captured debug session.
//
// Capture must be enabled with WithDebugCapture or WithDebugUI, and Run must
// have started.
func (s *Server) ExportDebugTrace(opts TraceExportOptions) ([]byte, error) {
	if s.debug.recorder == nil {
		return nil, ErrDebugTraceUnavailable
	}
	return s.debug.recorder.ExportTrace(debugui.TraceExportOptions(opts))
}

// SaveDebugTrace writes a JSON snapshot of the active debug UI session to path.
//
// The file is written with 0600 permissions because traces may contain source
// code, file paths, or other local project details.
func (s *Server) SaveDebugTrace(path string, opts TraceExportOptions) error {
	data, err := s.ExportDebugTrace(opts)
	if err != nil {
		return err
	}
	if err := writeDebugTraceFile(path, data); err != nil {
		return fmt.Errorf("save debug trace %s: %w", path, err)
	}
	return nil
}

func writeDebugTraceFile(path string, data []byte) (err error) {
	dir, name := filepath.Split(filepath.Clean(path))
	if name == "" || name == "." || name == string(filepath.Separator) {
		return fmt.Errorf("%w: missing file name", ErrInvalidDebugTracePath)
	}
	if dir == "" {
		dir = "."
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := root.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()

	if err := checkTraceTarget(root, name); err != nil {
		return err
	}
	return root.WriteFile(name, data, 0o600)
}

// checkTraceTarget rejects an existing target that is not a regular file.
func checkTraceTarget(root *os.Root, name string) error {
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: not a regular file", ErrInvalidDebugTracePath)
	}
	return nil
}
