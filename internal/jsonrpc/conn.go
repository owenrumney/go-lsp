package jsonrpc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ErrExit is returned by a notification handler to make Serve return.
var ErrExit = errors.New("jsonrpc: exit notification received")

// ErrConnClosed fails outbound calls still waiting when Serve returns.
var ErrConnClosed = errors.New("jsonrpc: connection closed")

// maxContentLength caps a message body so a bad header can't cause a huge allocation.
const maxContentLength = 128 << 20

// Conn is a JSON-RPC 2.0 connection over a Content-Length framed stream.
type Conn struct {
	reader                *bufio.Reader
	writer                io.Writer
	closer                io.Closer
	writeMu               sync.Mutex
	dispatcher            *Dispatcher
	cancelMu              sync.Mutex
	cancels               map[string]context.CancelFunc
	nextID                atomic.Int64
	pending               pendingCalls
	requestTimeout        time.Duration
	callTimeout           time.Duration
	maxConcurrentRequests int
	requestSem            chan struct{}
	handlers              sync.WaitGroup
	queue                 dispatchQueue
	exitOnce              sync.Once
	exitCh                chan struct{}
	closeOnce             sync.Once
	closedCh              chan struct{}
}

// pendingCalls maps request IDs to the channels awaiting their responses.
type pendingCalls struct {
	mu    sync.Mutex
	calls map[string]chan *Response
}

// dispatchQueue is an unbounded FIFO; ready is signalled after each push.
type dispatchQueue struct {
	mu    sync.Mutex
	items []any
	ready chan struct{}
}

// Pending is an outbound request awaiting its response.
type Pending struct {
	conn       *Conn
	id         ID
	method     string
	ch         chan *Response
	cancelOnce sync.Once
}

func NewConn(rw io.ReadWriteCloser, dispatcher *Dispatcher) *Conn {
	return &Conn{
		reader:     bufio.NewReader(rw),
		writer:     rw,
		closer:     rw,
		dispatcher: dispatcher,
		cancels:    make(map[string]context.CancelFunc),
		pending:    pendingCalls{calls: make(map[string]chan *Response)},
		queue:      dispatchQueue{ready: make(chan struct{}, 1)},
		exitCh:     make(chan struct{}),
		closedCh:   make(chan struct{}),
	}
}

// ReadMessage reads and decodes a single Content-Length framed JSON-RPC message.
func (c *Conn) ReadMessage() (any, error) {
	contentLen, err := ReadHeaders(c.reader)
	if err != nil {
		return nil, err
	}

	body := make([]byte, contentLen)
	if _, err := io.ReadFull(c.reader, body); err != nil {
		return nil, fmt.Errorf("jsonrpc: failed to read body: %w", err)
	}

	return DecodeMessage(body)
}

// ReadHeaders consumes one header block from r and returns its validated Content-Length.
func ReadHeaders(r interface{ ReadString(byte) (string, error) }) (int, error) {
	contentLen := -1
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return 0, fmt.Errorf("jsonrpc: failed to read header: %w", err)
		}
		line = strings.TrimSpace(line)
		if line == "" {
			break
		}
		if val, ok := strings.CutPrefix(line, "Content-Length:"); ok {
			val = strings.TrimSpace(val)
			contentLen, err = strconv.Atoi(val)
			if err != nil || contentLen <= 0 {
				return 0, fmt.Errorf("jsonrpc: invalid Content-Length: %s", val)
			}
		}
	}
	switch {
	case contentLen < 0:
		return 0, fmt.Errorf("jsonrpc: missing Content-Length header")
	case contentLen > maxContentLength:
		return 0, fmt.Errorf("jsonrpc: Content-Length %d exceeds maximum %d", contentLen, maxContentLength)
	}
	return contentLen, nil
}

// WriteMessage encodes and writes a JSON-RPC message with Content-Length framing.
func (c *Conn) WriteMessage(msg any) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("jsonrpc: write message: %w", err)
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	header := fmt.Sprintf("Content-Length: %d\r\n\r\n", len(data))
	if _, err := io.WriteString(c.writer, header); err != nil {
		return fmt.Errorf("jsonrpc: write message: %w", err)
	}
	if _, err := c.writer.Write(data); err != nil {
		return fmt.Errorf("jsonrpc: write message: %w", err)
	}
	return nil
}

// Serve reads messages in a loop and dispatches them in receipt order:
// notifications run serially on a worker goroutine, requests run concurrently
// but never start before an earlier notification completes. A blocking
// notification handler therefore delays everything behind it — long-running
// work belongs in a goroutine. $/cancelRequest, exit, and response routing are
// handled inline so cancellation, termination, and server-to-client calls
// always make progress.
//
// Serve returns ErrExit on the LSP exit notification and waits for in-flight
// request handlers before returning; the transport is closed on return. On a
// transport whose Close cannot interrupt a blocked Read (e.g. stdin), the
// reader goroutine remains parked until process exit.
func (c *Conn) Serve(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer c.handlers.Wait()
	defer cancel()
	// Must run before handlers.Wait: a handler blocked in Call would deadlock it.
	defer c.closeOnce.Do(func() { close(c.closedCh) })

	go c.closeOnDone(ctx)

	c.handlers.Add(1)
	go func() {
		defer c.handlers.Done()
		c.dispatchWorker(ctx)
	}()

	readCh := make(chan readResult)
	go c.readLoop(ctx, readCh)

	for {
		if err := c.serveErr(ctx); err != nil {
			return err
		}

		var r readResult
		select {
		case <-ctx.Done():
			return c.serveErr(ctx)
		case <-c.exitCh:
			return ErrExit
		case r = <-readCh:
		}
		if r.err != nil {
			if serveErr := c.serveErr(ctx); serveErr != nil {
				return serveErr
			}
			if !c.replyDecodeError(r.err) {
				return r.err
			}
			continue
		}

		c.route(ctx, r.msg)
	}
}

// closeOnDone closes the transport once ctx ends or exit arrives.
func (c *Conn) closeOnDone(ctx context.Context) {
	select {
	case <-ctx.Done():
	case <-c.exitCh:
	}
	if c.closer != nil {
		_ = c.closer.Close()
	}
}

type readResult struct {
	msg any
	err error
}

// readLoop feeds readCh until ctx ends or a read fails unrecoverably.
func (c *Conn) readLoop(ctx context.Context, readCh chan<- readResult) {
	for {
		msg, err := c.ReadMessage()
		select {
		case readCh <- readResult{msg, err}:
		case <-ctx.Done():
			return
		}
		if err != nil && !errors.Is(err, ErrParse) && !errors.Is(err, ErrInvalidMessage) {
			return
		}
	}
}

// replyDecodeError answers a decode error, which leaves the framing intact. It
// reports false when err is not one and the connection cannot continue.
func (c *Conn) replyDecodeError(err error) bool {
	var code int
	switch {
	case errors.Is(err, ErrParse):
		code = CodeParseError
	case errors.Is(err, ErrInvalidMessage):
		code = CodeInvalidRequest
	default:
		return false
	}
	_ = c.WriteMessage(NewErrorResponse(ID{}, NewError(code, err.Error())))
	return true
}

func (c *Conn) route(ctx context.Context, msg any) {
	switch m := msg.(type) {
	case *Request:
		reqCtx, reqCancel := context.WithCancel(ctx) //nolint:gosec // released via finishRequest
		c.cancelMu.Lock()
		c.cancels[m.ID.String()] = reqCancel
		c.cancelMu.Unlock()
		c.queue.push(queuedRequest{req: m, ctx: reqCtx})
	case *Notification:
		switch m.Method {
		case "$/cancelRequest":
			c.handleCancel(m)
		case "exit":
			// Inline so the server can always terminate, even with the
			// dispatch queue backed up.
			c.handleNotification(ctx, m)
		default:
			c.queue.push(m)
		}
	case *Response:
		c.pending.route(m)
	}
}

func (c *Conn) serveErr(ctx context.Context) error {
	select {
	case <-c.exitCh:
		return ErrExit
	default:
	}
	return ctx.Err()
}

func (q *dispatchQueue) push(msg any) {
	q.mu.Lock()
	q.items = append(q.items, msg)
	q.mu.Unlock()
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

func (q *dispatchQueue) pop() (any, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) == 0 {
		return nil, false
	}
	msg := q.items[0]
	q.items = q.items[1:]
	return msg, true
}

// queuedRequest pairs a request with the receipt-scoped context that
// $/cancelRequest cancels.
type queuedRequest struct {
	req *Request
	ctx context.Context
}

func (c *Conn) dispatchWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.queue.ready:
		}
		for {
			msg, ok := c.queue.pop()
			if !ok {
				break
			}

			switch m := msg.(type) {
			case queuedRequest:
				c.handlers.Add(1)
				go func() {
					defer c.handlers.Done()
					c.handleRequestWithLimit(m.ctx, m.req)
				}()
			case *Notification:
				c.handleNotification(ctx, m)
			}
		}
	}
}

func (c *Conn) signalExit() {
	c.exitOnce.Do(func() { close(c.exitCh) })
}

// SetRequestTimeout sets a default timeout for all incoming requests.
// A zero duration means no timeout (the default).
func (c *Conn) SetRequestTimeout(d time.Duration) {
	c.requestTimeout = d
}

// SetCallTimeout bounds how long Call waits for the peer to respond.
// A zero duration means no timeout (the default).
func (c *Conn) SetCallTimeout(d time.Duration) {
	c.callTimeout = d
}

// SetMaxConcurrentRequests limits how many incoming requests may run at once.
// A value <= 0 keeps the default unlimited behavior.
func (c *Conn) SetMaxConcurrentRequests(n int) {
	c.maxConcurrentRequests = n
	if n <= 0 {
		c.requestSem = nil
		return
	}
	c.requestSem = make(chan struct{}, n)
}

func (c *Conn) handleRequestWithLimit(ctx context.Context, req *Request) {
	if c.requestSem != nil {
		select {
		case c.requestSem <- struct{}{}:
			defer func() { <-c.requestSem }()
		case <-ctx.Done():
			c.finishRequest(req.ID.String())
			_ = c.WriteMessage(NewErrorResponse(req.ID, NewError(CodeRequestCancelled, "request cancelled while queued")))
			return
		}
	}
	c.handleRequest(ctx, req)
}

func (c *Conn) handleRequest(ctx context.Context, req *Request) {
	idStr := req.ID.String()
	if c.requestTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.requestTimeout)
		defer cancel()
	}

	defer func() {
		if r := recover(); r != nil {
			resp := NewErrorResponse(req.ID, NewError(CodeInternalError, fmt.Sprintf("panic in handler %s: %v", req.Method, r)))
			_ = c.WriteMessage(resp)
		}
		c.finishRequest(idStr)
	}()

	if ctx.Err() != nil {
		_ = c.WriteMessage(NewErrorResponse(req.ID, NewError(CodeRequestCancelled, ctx.Err().Error())))
		return
	}
	resp := c.dispatcher.HandleRequest(ctx, req)
	_ = c.WriteMessage(resp)
}

// finishRequest releases a request's receipt-scoped cancel, if registered.
func (c *Conn) finishRequest(id string) {
	c.cancelMu.Lock()
	cancel := c.cancels[id]
	delete(c.cancels, id)
	c.cancelMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (c *Conn) handleNotification(ctx context.Context, notif *Notification) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("panic in notification handler", "method", notif.Method, "panic", r)
		}
	}()

	if notif.Method == "$/cancelRequest" {
		c.handleCancel(notif)
		return
	}
	if err := c.dispatcher.HandleNotification(ctx, notif); errors.Is(err, ErrExit) {
		c.signalExit()
	}
}

func (c *Conn) handleCancel(notif *Notification) {
	var params struct {
		ID ID `json:"id"`
	}
	if err := json.Unmarshal(notif.Params, &params); err != nil {
		return
	}

	c.cancelMu.Lock()
	cancel, ok := c.cancels[params.ID.String()]
	c.cancelMu.Unlock()

	if ok {
		cancel()
	}
}

// Call sends a request to the peer and waits for a response. If ctx is
// cancelled or the call times out first, the peer is sent $/cancelRequest.
func (c *Conn) Call(ctx context.Context, method string, params any) (*Response, error) {
	// Deadline starts before the write so a slow send counts against it.
	if c.callTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.callTimeout)
		defer cancel()
	}

	p, err := c.CallAsync(method, params)
	if err != nil {
		return nil, err
	}
	return p.Wait(ctx)
}

// CallAsync sends a request and returns before the response arrives. The
// caller must call Wait to free the pending slot; SetCallTimeout does not
// apply, so supply a deadline through the Wait context.
func (c *Conn) CallAsync(method string, params any) (*Pending, error) {
	id := IntID(c.nextID.Add(1))
	req, err := NewRequest(id, method, params)
	if err != nil {
		return nil, err
	}

	ch := make(chan *Response, 1)

	c.pending.add(id, ch)

	p := &Pending{conn: c, id: id, method: method, ch: ch}

	if err := c.WriteMessage(req); err != nil {
		p.release()
		return nil, fmt.Errorf("%s: %w", method, err)
	}
	return p, nil
}

// ID returns the JSON-RPC request ID, for matching against $/cancelRequest.
func (p *Pending) ID() ID { return p.id }

// Wait blocks until the response arrives, ctx is done, or the connection closes.
// A ctx that expires first sends $/cancelRequest to the peer.
func (p *Pending) Wait(ctx context.Context) (*Response, error) {
	defer p.release()

	select {
	case resp := <-p.ch:
		return resp, nil
	case <-p.conn.closedCh:
		// A response routed just before close must still win.
		select {
		case resp := <-p.ch:
			return resp, nil
		default:
		}
		return nil, fmt.Errorf("%s: %w", p.method, ErrConnClosed)
	case <-ctx.Done():
		p.Cancel()
		return nil, fmt.Errorf("%s: %w", p.method, ctx.Err())
	}
}

// Cancel tells the peer to abandon the request. Safe to call more than once.
func (p *Pending) Cancel() {
	p.cancelOnce.Do(func() {
		params := struct {
			ID ID `json:"id"`
		}{ID: p.id}
		_ = p.conn.Notify(context.Background(), "$/cancelRequest", params)
	})
}

func (p *Pending) release() {
	p.conn.pending.remove(p.id)
}

func (p *pendingCalls) add(id ID, ch chan *Response) {
	p.mu.Lock()
	p.calls[id.String()] = ch
	p.mu.Unlock()
}

func (p *pendingCalls) remove(id ID) {
	p.mu.Lock()
	delete(p.calls, id.String())
	p.mu.Unlock()
}

func (p *pendingCalls) route(resp *Response) {
	p.mu.Lock()
	ch, ok := p.calls[resp.ID.String()]
	p.mu.Unlock()
	if ok {
		// Non-blocking: a duplicate response must not wedge the read loop.
		select {
		case ch <- resp:
		default:
		}
	}
}

// Notify sends a notification to the peer.
func (c *Conn) Notify(_ context.Context, method string, params any) error {
	notif, err := NewNotification(method, params)
	if err != nil {
		return err
	}
	return c.WriteMessage(notif)
}
