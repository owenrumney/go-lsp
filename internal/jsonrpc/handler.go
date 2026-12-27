package jsonrpc

import (
	"context"
	"encoding/json"
	"errors"
)

// MethodHandler handles a JSON-RPC request and returns a result or error.
type MethodHandler func(ctx context.Context, params json.RawMessage) (any, error)

// NotificationHandler handles a JSON-RPC notification.
type NotificationHandler func(ctx context.Context, params json.RawMessage) error

// UnknownMethodHandler handles requests for methods with no registered handler.
type UnknownMethodHandler func(ctx context.Context, method string, params json.RawMessage) (any, error)

// UnknownNotificationHandler handles notifications with no registered handler.
type UnknownNotificationHandler func(ctx context.Context, method string, params json.RawMessage) error

// Dispatcher routes JSON-RPC methods to their handlers.
type Dispatcher struct {
	methods             map[string]MethodHandler
	notifications       map[string]NotificationHandler
	unknown             UnknownMethodHandler
	unknownNotification UnknownNotificationHandler
}

func NewDispatcher() *Dispatcher {
	return &Dispatcher{
		methods:       make(map[string]MethodHandler),
		notifications: make(map[string]NotificationHandler),
	}
}

func (d *Dispatcher) RegisterMethod(method string, handler MethodHandler) {
	d.methods[method] = handler
}

func (d *Dispatcher) RegisterNotification(method string, handler NotificationHandler) {
	d.notifications[method] = handler
}

// SetUnknownMethodHandler installs a fallback for unregistered methods,
// replacing the default MethodNotFound response.
func (d *Dispatcher) SetUnknownMethodHandler(h UnknownMethodHandler) {
	d.unknown = h
}

// SetUnknownNotificationHandler installs a fallback for unregistered
// notifications, which are otherwise dropped.
func (d *Dispatcher) SetUnknownNotificationHandler(h UnknownNotificationHandler) {
	d.unknownNotification = h
}

func (d *Dispatcher) HandleRequest(ctx context.Context, req *Request) *Response {
	handler, ok := d.methods[req.Method]
	if !ok {
		if d.unknown == nil {
			return NewErrorResponse(req.ID, NewMethodNotFound(req.Method))
		}
		handler = func(ctx context.Context, params json.RawMessage) (any, error) {
			return d.unknown(ctx, req.Method, params)
		}
	}

	result, err := handler(ctx, req.Params)
	if err != nil {
		if respErr, ok := errors.AsType[*ResponseError](err); ok {
			if err != error(respErr) {
				respErr = &ResponseError{Code: respErr.Code, Message: err.Error(), Data: respErr.Data}
			}
			return NewErrorResponse(req.ID, respErr)
		}
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return NewErrorResponse(req.ID, NewError(CodeRequestCancelled, err.Error()))
		}
		return NewErrorResponse(req.ID, NewError(CodeInternalError, err.Error()))
	}

	resp, err := NewResponse(req.ID, result)
	if err != nil {
		return NewErrorResponse(req.ID, NewError(CodeInternalError, "failed to marshal result: "+err.Error()))
	}
	return resp
}

func (d *Dispatcher) HandleNotification(ctx context.Context, notif *Notification) error {
	handler, ok := d.notifications[notif.Method]
	if !ok {
		if d.unknownNotification == nil {
			return nil
		}
		return d.unknownNotification(ctx, notif.Method, notif.Params)
	}
	return handler(ctx, notif.Params)
}
