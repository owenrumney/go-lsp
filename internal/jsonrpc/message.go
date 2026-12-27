package jsonrpc

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

const Version = "2.0"

// ErrParse marks a body that is not valid JSON; framing is intact so the
// connection can recover.
var ErrParse = errors.New("jsonrpc: parse error")

// ErrInvalidMessage marks valid JSON that is not a JSON-RPC message; recoverable.
var ErrInvalidMessage = errors.New("jsonrpc: invalid message")

// ID represents a JSON-RPC 2.0 request ID, which can be a string or integer.
type ID struct {
	value any // string or int64
}

func IntID(v int64) ID     { return ID{value: v} }
func StringID(v string) ID { return ID{value: v} }

func (id ID) IsZero() bool { return id.value == nil }

// Int returns the ID as an integer, and false if it was encoded as a string.
func (id ID) Int() (int64, bool) {
	v, ok := id.value.(int64)
	return v, ok
}

func (id ID) String() string {
	switch v := id.value.(type) {
	case string:
		return v
	case int64:
		return fmt.Sprintf("%d", v)
	default:
		return ""
	}
}

func (id ID) MarshalJSON() ([]byte, error) {
	if id.value == nil {
		return []byte("null"), nil
	}
	return json.Marshal(id.value)
}

func (id *ID) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		id.value = nil
		return nil
	}

	var n int64
	if err := json.Unmarshal(data, &n); err == nil {
		id.value = n
		return nil
	}

	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		id.value = s
		return nil
	}

	return fmt.Errorf("jsonrpc: ID must be a string or number, got %s", string(data))
}

// Request is a JSON-RPC 2.0 request.
type Request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      ID              `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// Response is a JSON-RPC 2.0 response.
type Response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      ID              `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *ResponseError  `json:"error,omitempty"`
}

// RawResult returns the undecoded result, or the response error if there is one.
func (r *Response) RawResult() (json.RawMessage, error) {
	if r.Error != nil {
		return nil, r.Error
	}
	return r.Result, nil
}

// Notification is a JSON-RPC 2.0 notification (no ID).
type Notification struct {
	JSONRPC string          `json:"jsonrpc"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// NewRequest creates a request with the given method and params.
func NewRequest(id ID, method string, params any) (*Request, error) {
	raw, err := marshalParams(params)
	if err != nil {
		return nil, fmt.Errorf("jsonrpc: %s params: %w", method, err)
	}
	return &Request{JSONRPC: Version, ID: id, Method: method, Params: raw}, nil
}

// NewResponse creates a successful response; a nil result encodes as an
// explicit null since the spec requires the result member.
func NewResponse(id ID, result any) (*Response, error) {
	raw, err := marshalParams(result)
	if err != nil {
		return nil, fmt.Errorf("jsonrpc: result for request %s: %w", id, err)
	}
	if raw == nil {
		raw = json.RawMessage("null")
	}
	return &Response{JSONRPC: Version, ID: id, Result: raw}, nil
}

// NewErrorResponse creates an error response.
func NewErrorResponse(id ID, respErr *ResponseError) *Response {
	return &Response{JSONRPC: Version, ID: id, Error: respErr}
}

// NewNotification creates a notification.
func NewNotification(method string, params any) (*Notification, error) {
	raw, err := marshalParams(params)
	if err != nil {
		return nil, fmt.Errorf("jsonrpc: %s params: %w", method, err)
	}
	return &Notification{JSONRPC: Version, Method: method, Params: raw}, nil
}

// rawMessage is used for initial JSON parsing to determine the message type.
type rawMessage struct {
	JSONRPC string           `json:"jsonrpc"`
	ID      *json.RawMessage `json:"id,omitempty"`
	Method  *string          `json:"method,omitempty"`
	Params  json.RawMessage  `json:"params,omitempty"`
	Result  json.RawMessage  `json:"result,omitempty"`
	Error   *ResponseError   `json:"error,omitempty"`
}

// DecodeMessage decodes a JSON-RPC message into a Request, Response, or Notification.
func DecodeMessage(data []byte) (any, error) {
	if trimmed := bytes.TrimLeft(data, " \t\r\n"); len(trimmed) > 0 && trimmed[0] == '[' {
		return nil, fmt.Errorf("%w: batch messages are not supported", ErrInvalidMessage)
	}

	var raw rawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrParse, err)
	}

	if raw.Method == nil {
		return decodeResponse(raw)
	}
	if raw.ID != nil {
		return decodeRequest(raw)
	}
	if hasNullID(data) {
		return nil, fmt.Errorf("%w: request id must not be null", ErrInvalidMessage)
	}
	return &Notification{
		JSONRPC: raw.JSONRPC,
		Method:  *raw.Method,
		Params:  raw.Params,
	}, nil
}

// IsNull reports whether raw is empty or a JSON null.
func IsNull(raw json.RawMessage) bool {
	return len(raw) == 0 || string(raw) == "null"
}

// marshalParams returns nil for nil params.
func marshalParams(v any) (json.RawMessage, error) {
	if v == nil {
		return nil, nil
	}
	return json.Marshal(v)
}

func decodeRequest(raw rawMessage) (any, error) {
	id, err := decodeID(raw.ID)
	if err != nil {
		return nil, err
	}
	return &Request{
		JSONRPC: raw.JSONRPC,
		ID:      id,
		Method:  *raw.Method,
		Params:  raw.Params,
	}, nil
}

func decodeResponse(raw rawMessage) (any, error) {
	if raw.ID == nil && raw.Result == nil && raw.Error == nil {
		return nil, fmt.Errorf("%w: cannot determine message type", ErrInvalidMessage)
	}
	id, err := decodeID(raw.ID)
	if err != nil {
		return nil, err
	}
	return &Response{
		JSONRPC: raw.JSONRPC,
		ID:      id,
		Result:  raw.Result,
		Error:   raw.Error,
	}, nil
}

// decodeID returns the zero ID when raw is nil, as in ParseError responses.
func decodeID(raw *json.RawMessage) (ID, error) {
	var id ID
	if raw == nil {
		return id, nil
	}
	if err := json.Unmarshal(*raw, &id); err != nil {
		return ID{}, fmt.Errorf("%w: %w", ErrInvalidMessage, err)
	}
	return id, nil
}

// hasNullID tells an explicit null id from an absent one; rawMessage decodes
// both to a nil pointer.
func hasNullID(data []byte) bool {
	var probe struct {
		ID json.RawMessage `json:"id"`
	}
	err := json.Unmarshal(data, &probe)
	return err == nil && string(probe.ID) == "null"
}
