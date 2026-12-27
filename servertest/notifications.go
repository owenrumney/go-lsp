package servertest

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/owenrumney/go-lsp/lsp"
)

// Notification is a server-to-client notification captured by the harness.
type Notification struct {
	Method string
	Params json.RawMessage
}

type notifStore struct {
	mu          sync.Mutex
	cond        *sync.Cond
	all         []Notification
	diagnostics []lsp.PublishDiagnosticsParams
	messages    []lsp.ShowMessageParams
	logMessages []lsp.LogMessageParams
}

func newNotifStore() *notifStore {
	s := &notifStore{}
	s.cond = sync.NewCond(&s.mu)
	return s
}

func (s *notifStore) add(method string, params json.RawMessage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.cond.Broadcast()

	s.all = append(s.all, Notification{Method: method, Params: cloneRawMessage(params)})

	switch method {
	case "textDocument/publishDiagnostics":
		var p lsp.PublishDiagnosticsParams
		if err := json.Unmarshal(params, &p); err == nil {
			s.diagnostics = append(s.diagnostics, p)
		}
	case "window/showMessage":
		var p lsp.ShowMessageParams
		if err := json.Unmarshal(params, &p); err == nil {
			s.messages = append(s.messages, p)
		}
	case "window/logMessage":
		var p lsp.LogMessageParams
		if err := json.Unmarshal(params, &p); err == nil {
			s.logMessages = append(s.logMessages, p)
		}
	}
}

func (s *notifStore) latestDiagnostics(uri lsp.DocumentURI) []lsp.Diagnostic {
	s.mu.Lock()
	defer s.mu.Unlock()
	diags, _ := s.findDiagnostics(uri)
	return diags
}

// findDiagnostics returns the latest diagnostics for uri. Caller holds mu.
func (s *notifStore) findDiagnostics(uri lsp.DocumentURI) ([]lsp.Diagnostic, bool) {
	for i := len(s.diagnostics) - 1; i >= 0; i-- {
		if s.diagnostics[i].URI == uri {
			return s.diagnostics[i].Diagnostics, true
		}
	}
	return nil, false
}

func (s *notifStore) allDiagnostics() []lsp.PublishDiagnosticsParams {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]lsp.PublishDiagnosticsParams{}, s.diagnostics...)
}

func (s *notifStore) clearDiagnostics() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.diagnostics = nil
}

func (s *notifStore) allMessages() []lsp.ShowMessageParams {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]lsp.ShowMessageParams{}, s.messages...)
}

func (s *notifStore) allLogMessages() []lsp.LogMessageParams {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]lsp.LogMessageParams{}, s.logMessages...)
}

func (s *notifStore) notifications() []Notification {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]Notification, len(s.all))
	copy(out, s.all)
	for i := range out {
		out[i].Params = cloneRawMessage(out[i].Params)
	}
	return out
}

func (s *notifStore) waitMessage(ctx context.Context) (lsp.ShowMessageParams, error) {
	return waitFor(ctx, s.cond, "window/showMessage", func() (lsp.ShowMessageParams, bool) {
		return last(s.messages)
	})
}

func (s *notifStore) waitLogMessage(ctx context.Context) (lsp.LogMessageParams, error) {
	return waitFor(ctx, s.cond, "window/logMessage", func() (lsp.LogMessageParams, bool) {
		return last(s.logMessages)
	})
}

func (s *notifStore) waitDiagnostics(ctx context.Context, uri lsp.DocumentURI) ([]lsp.Diagnostic, error) {
	return waitFor(ctx, s.cond, "diagnostics for "+string(uri), func() ([]lsp.Diagnostic, bool) {
		return s.findDiagnostics(uri)
	})
}

func (s *notifStore) waitNotification(ctx context.Context, method string) (Notification, error) {
	return waitFor(ctx, s.cond, cmp.Or(method, "any notification"), func() (Notification, bool) {
		for _, n := range s.all {
			if method == "" || n.Method == method {
				n.Params = cloneRawMessage(n.Params)
				return n, true
			}
		}
		return Notification{}, false
	})
}

// Diagnostics returns the most recent diagnostics for the given URI.
func (h *Harness) Diagnostics(uri lsp.DocumentURI) []lsp.Diagnostic {
	return h.notifs.latestDiagnostics(uri)
}

// AllDiagnostics returns all collected diagnostics notifications.
func (h *Harness) AllDiagnostics() []lsp.PublishDiagnosticsParams {
	return h.notifs.allDiagnostics()
}

// Messages returns all collected showMessage notifications.
func (h *Harness) Messages() []lsp.ShowMessageParams {
	return h.notifs.allMessages()
}

// LogMessages returns all collected logMessage notifications.
func (h *Harness) LogMessages() []lsp.LogMessageParams {
	return h.notifs.allLogMessages()
}

// WaitForMessage waits until a window/showMessage notification is received and returns the latest.
func (h *Harness) WaitForMessage(ctx context.Context) (lsp.ShowMessageParams, error) {
	return h.notifs.waitMessage(ctx)
}

// WaitForLogMessage waits until a window/logMessage notification is received and returns the latest.
func (h *Harness) WaitForLogMessage(ctx context.Context) (lsp.LogMessageParams, error) {
	return h.notifs.waitLogMessage(ctx)
}

// WaitForDiagnostics waits until diagnostics are published for the given URI.
// If diagnostics already exist, the latest are returned immediately.
func (h *Harness) WaitForDiagnostics(ctx context.Context, uri lsp.DocumentURI) ([]lsp.Diagnostic, error) {
	return h.notifs.waitDiagnostics(ctx, uri)
}

// Notifications returns every notification the server has sent, in order.
func (h *Harness) Notifications() []Notification {
	return h.notifs.notifications()
}

// WaitForNotification waits until the server sends a matching notification and returns the first.
// Pass an empty method to wait for any notification.
func (h *Harness) WaitForNotification(ctx context.Context, method string) (Notification, error) {
	return h.notifs.waitNotification(ctx, method)
}

// ClearDiagnostics removes all collected diagnostics.
func (h *Harness) ClearDiagnostics() {
	h.notifs.clearDiagnostics()
}

// waitFor returns the first value find reports, calling it with cond.L held after each broadcast.
func waitFor[T any](ctx context.Context, cond *sync.Cond, what string, find func() (T, bool)) (T, error) {
	cond.L.Lock()
	defer cond.L.Unlock()

	for {
		if v, ok := find(); ok {
			return v, nil
		}
		if err := waitCond(ctx, cond); err != nil {
			var zero T
			return zero, fmt.Errorf("waiting for %s: %w", what, err)
		}
	}
}

func last[T any](items []T) (T, bool) {
	if len(items) == 0 {
		var zero T
		return zero, false
	}
	return items[len(items)-1], true
}

func waitCond(ctx context.Context, cond *sync.Cond) error {
	stop := context.AfterFunc(ctx, func() {
		cond.L.Lock()
		cond.Broadcast()
		cond.L.Unlock()
	})
	defer stop()

	cond.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	return nil
}
