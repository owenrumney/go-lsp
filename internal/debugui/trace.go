package debugui

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"time"
)

const TraceVersion = 1

// TraceExportOptions controls how a debug trace is exported.
type TraceExportOptions struct {
	RedactDocumentText bool
	RedactFilePaths    bool
	RedactLogs         bool
	Pretty             bool
}

// Trace is a portable snapshot of a debug UI session.
type Trace struct {
	Version      int             `json:"version"`
	CreatedAt    time.Time       `json:"createdAt"`
	Messages     []Entry         `json:"messages"`
	Logs         []LogEntry      `json:"logs,omitempty"`
	Capabilities json.RawMessage `json:"capabilities,omitempty"`
}

func redactTrace(trace *Trace, opts TraceExportOptions) {
	if opts.RedactLogs {
		trace.Logs = nil
	}

	for i := range trace.Messages {
		trace.Messages[i].Body = redactRawMessage(trace.Messages[i].Body, opts)
	}

	if opts.RedactFilePaths {
		for i := range trace.Logs {
			trace.Logs[i].Message = redactFilePaths(trace.Logs[i].Message)
		}
		trace.Capabilities = redactRawMessage(trace.Capabilities, opts)
	}
}

func redactRawMessage(raw json.RawMessage, opts TraceExportOptions) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}

	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		if opts.RedactFilePaths {
			return json.RawMessage(strconvQuote(redactFilePaths(string(raw))))
		}
		return append(json.RawMessage(nil), raw...)
	}

	redactValue(v, opts)

	data, err := json.Marshal(v)
	if err != nil {
		return append(json.RawMessage(nil), raw...)
	}
	return data
}

func redactValue(v any, opts TraceExportOptions) {
	switch x := v.(type) {
	case map[string]any:
		redactMap(x, opts)
	case []any:
		redactSlice(x, opts)
	}
}

func redactMap(m map[string]any, opts TraceExportOptions) {
	for k, child := range m {
		if opts.RedactDocumentText && isDocumentTextKey(k) {
			m[k] = "[redacted]"
			continue
		}
		m[k] = redactChild(child, opts)
	}
	if !opts.RedactFilePaths {
		return
	}
	for k, child := range m {
		redactedKey := redactFilePaths(k)
		if redactedKey != k {
			delete(m, k)
			m[redactedKey] = child
		}
	}
}

func redactSlice(s []any, opts TraceExportOptions) {
	for i, child := range s {
		s[i] = redactChild(child, opts)
	}
}

func redactChild(child any, opts TraceExportOptions) any {
	if s, ok := child.(string); ok && opts.RedactFilePaths {
		return redactFilePaths(s)
	}
	redactValue(child, opts)
	return child
}

func isDocumentTextKey(key string) bool {
	switch key {
	case "text", "newText":
		return true
	default:
		return false
	}
}

var (
	fileURIRe = regexp.MustCompile(`file://[^\s"',)}\]]+`)
	pathRe    = regexp.MustCompile(`(?:/[A-Za-z0-9._@-]+){2,}`)
)

func redactFilePaths(s string) string {
	s = fileURIRe.ReplaceAllString(s, "file://[redacted]")
	return pathRe.ReplaceAllStringFunc(s, func(match string) string {
		if strings.HasPrefix(match, "/api/") {
			return match
		}
		return "/[redacted]"
	})
}

func strconvQuote(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	_ = enc.Encode(s)
	return strings.TrimSpace(b.String())
}
