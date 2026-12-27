package debugui

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/owenrumney/go-lsp/internal/jsonrpc"
)

// Tap wraps an io.ReadWriteCloser and intercepts Content-Length framed messages,
// sending copies to the Store. All bytes pass through unmodified.
type Tap struct {
	inner io.ReadWriteCloser
	store *Store

	readMu  sync.Mutex
	readBuf bytes.Buffer

	writeMu  sync.Mutex
	writeBuf bytes.Buffer
}

// NewTap creates a Tap that wraps inner and sends captured messages to store.
func NewTap(inner io.ReadWriteCloser, store *Store) *Tap {
	return &Tap{inner: inner, store: store}
}

func (t *Tap) Read(p []byte) (int, error) {
	n, err := t.inner.Read(p)
	if n > 0 {
		t.readMu.Lock()
		t.readBuf.Write(p[:n])
		t.extractMessages(&t.readBuf, "client→server")
		t.readMu.Unlock()
	}
	return n, err
}

func (t *Tap) Write(p []byte) (int, error) {
	n, err := t.inner.Write(p)
	if n > 0 {
		t.writeMu.Lock()
		t.writeBuf.Write(p[:n])
		t.extractMessages(&t.writeBuf, "server→client")
		t.writeMu.Unlock()
	}
	return n, err
}

func (t *Tap) Close() error {
	return t.inner.Close()
}

// extractMessages parses Content-Length framed messages from buf, sending complete
// messages to the store. Incomplete data stays in buf; an invalid frame is skipped.
func (t *Tap) extractMessages(buf *bytes.Buffer, direction string) {
	for {
		data := buf.Bytes()
		headers := bytes.NewBuffer(data)
		contentLen, err := jsonrpc.ReadHeaders(headers)
		if errors.Is(err, io.EOF) {
			return
		}
		if err != nil {
			skipInvalidFrame(buf, len(data)-headers.Len())
			continue
		}
		headerEnd := len(data) - headers.Len()
		totalLen := headerEnd + contentLen
		if len(data) < totalLen {
			return
		}
		body := make([]byte, contentLen)
		copy(body, data[headerEnd:totalLen])
		// Consume the parsed message from the buffer.
		buf.Next(totalLen)
		t.store.Add(direction, body)
	}
}

// skipInvalidFrame advances buf to the next Content-Length header, or past the
// consumed bytes if there is none.
func skipInvalidFrame(buf *bytes.Buffer, consumed int) {
	if i := bytes.Index(buf.Bytes()[1:], []byte("Content-Length:")); i >= 0 {
		consumed = i + 1
	}
	buf.Next(consumed)
}

// FormatMessage wraps a JSON body in a Content-Length framed message.
// Useful for testing.
func FormatMessage(body []byte) []byte {
	return []byte(fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(body), body))
}
