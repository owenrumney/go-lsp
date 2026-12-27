package debugui

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/owenrumney/go-lsp/internal/jsonrpc"
)

const maxEntries = 10000

// Entry is a captured LSP message.
type Entry struct {
	ID         int             `json:"id"`
	Timestamp  time.Time       `json:"timestamp"`
	Direction  string          `json:"direction"`
	MsgType    string          `json:"msgType"`
	Method     string          `json:"method"`
	RPCID      string          `json:"rpcId"`
	Body       json.RawMessage `json:"body"`
	PairedWith int             `json:"pairedWith"`
}

// Store is a thread-safe ring buffer of captured LSP messages with request/response correlation.
type Store struct {
	*ring[Entry]
	pending  map[string]int // rpcID -> entry ID for unmatched requests
	logStore *LogStore      // optional: cross-post window/logMessage notifications
}

// NewStore creates a new Store. If logStore is non-nil, window/logMessage
// notifications are automatically cross-posted to it.
func NewStore(logStore *LogStore) *Store {
	return &Store{
		ring:     newRing[Entry](maxEntries),
		pending:  make(map[string]int),
		logStore: logStore,
	}
}

// Add decodes a raw JSON-RPC message, correlates it, stores it, and notifies subscribers.
func (s *Store) Add(direction string, raw []byte) {
	e := Entry{
		Timestamp:  time.Now(),
		Direction:  direction,
		Body:       json.RawMessage(append([]byte(nil), raw...)),
		PairedWith: -1,
	}
	e.MsgType, e.Method, e.RPCID = classify(raw)

	s.add(func(id int) Entry {
		e.ID = id
		s.correlate(&e)
		return e
	})
	s.crossPostLog(e)
}

// correlate pairs a response with its request. Caller holds mu.
func (s *Store) correlate(e *Entry) {
	if e.RPCID == "" {
		return
	}
	switch e.MsgType {
	case "request":
		s.pending[e.RPCID] = e.ID
	case "response":
		if reqID, ok := s.pending[e.RPCID]; ok {
			e.PairedWith = reqID
			s.updatePairedWith(reqID, e.ID)
			delete(s.pending, e.RPCID)
		}
	}
}

func (s *Store) updatePairedWith(entryID, pairedID int) {
	for i := range s.entries {
		if s.entries[i].ID == entryID {
			s.entries[i].PairedWith = pairedID
			return
		}
	}
}

// crossPostLog copies window/logMessage notifications to the log store.
func (s *Store) crossPostLog(e Entry) {
	if s.logStore == nil || e.Method != "window/logMessage" {
		return
	}
	var rpc struct {
		Params json.RawMessage `json:"params"`
	}
	if json.Unmarshal(e.Body, &rpc) != nil || rpc.Params == nil {
		return
	}
	var params struct {
		Type    int    `json:"type"`
		Message string `json:"message"`
	}
	if json.Unmarshal(rpc.Params, &params) != nil {
		return
	}
	level := "info"
	switch params.Type {
	case 1:
		level = "error"
	case 2:
		level = "warning"
	case 4:
		level = "log"
	}
	s.logStore.Add(level, params.Message)
}

// Clear removes all entries and resets correlation state.
func (s *Store) Clear() {
	s.mu.Lock()
	s.reset()
	s.pending = make(map[string]int)
	s.mu.Unlock()
}

// Search returns entries where method or body contains the query substring.
func (s *Store) Search(query string) []Entry {
	query = strings.ToLower(query)
	s.mu.RLock()
	defer s.mu.RUnlock()

	var result []Entry
	for _, e := range s.entries {
		if strings.Contains(strings.ToLower(e.Method), query) ||
			strings.Contains(strings.ToLower(string(e.Body)), query) {
			result = append(result, e)
		}
	}
	return result
}

// Entry returns a single entry by ID, or nil if not found.
func (s *Store) Entry(id int) *Entry {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for i := range s.entries {
		if s.entries[i].ID == id {
			e := s.entries[i]
			return &e
		}
	}
	return nil
}

func classify(raw []byte) (msgType, method, rpcID string) {
	var msg struct {
		ID     *json.RawMessage `json:"id,omitempty"`
		Method *string          `json:"method,omitempty"`
	}
	_ = json.Unmarshal(raw, &msg)

	hasID := msg.ID != nil && !jsonrpc.IsNull(*msg.ID)

	switch {
	case hasID && msg.Method != nil:
		return "request", *msg.Method, trimQuotes(string(*msg.ID))
	case hasID:
		return "response", "", trimQuotes(string(*msg.ID))
	case msg.Method != nil:
		return "notification", *msg.Method, ""
	default:
		return "", "", ""
	}
}

func trimQuotes(s string) string {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return s[1 : len(s)-1]
	}
	return s
}
