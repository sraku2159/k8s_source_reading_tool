package gopls

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
)

// LSP の JSON-RPC 2.0 のメッセージを Content-Length の枠で読み書きする、最小限の接続。
// experiments/code-nav/internal/lsp の計測用のクライアントを元にしている。

// maxMessageBytes は1つのメッセージの大きさの上限。gopls の応答は大きくても数 MB なので、壊れた Content-Length で
// メモリを使い切らないように上限を置く。
const maxMessageBytes = 256 << 20

type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *responseError  `json:"error,omitempty"`
}

type responseError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *responseError) Error() string { return fmt.Sprintf("jsonrpc error %d: %s", e.Code, e.Message) }

func writeMessage(w io.Writer, v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "Content-Length: %d\r\n\r\n", len(body)); err != nil {
		return err
	}
	_, err = w.Write(body)
	return err
}

func readMessage(r *bufio.Reader) (*message, error) {
	length := -1
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		if v, ok := strings.CutPrefix(line, "Content-Length: "); ok {
			if length, err = strconv.Atoi(v); err != nil {
				return nil, fmt.Errorf("bad Content-Length %q: %w", v, err)
			}
		}
	}
	if length < 0 || length > maxMessageBytes {
		return nil, fmt.Errorf("bad Content-Length %d", length)
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	var m message
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// handlers は、サーバーから届く通知と要求を受け取る。
type handlers struct {
	notify  func(method string, params json.RawMessage)
	request func(method string, params json.RawMessage) (any, error)
}

// conn は1つのサーバーとの接続。
type conn struct {
	w       io.WriteCloser
	h       handlers
	wmu     sync.Mutex
	mu      sync.Mutex
	nextID  int
	pending map[string]chan *message
	closed  chan struct{}
	// readErr は closed を閉じる前に書くので、closed が閉じたあとは読んでよい。
	readErr error
}

// errClosed は、接続が閉じたあとの要求に返す。
var errClosed = errors.New("gopls connection closed")

func newConn(r io.Reader, w io.WriteCloser, h handlers) *conn {
	c := &conn{w: w, h: h, pending: map[string]chan *message{}, closed: make(chan struct{})}
	go c.readLoop(bufio.NewReaderSize(r, 1<<20))
	return c
}

func (c *conn) send(v any) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	return writeMessage(c.w, v)
}

func (c *conn) readLoop(r *bufio.Reader) {
	for {
		m, err := readMessage(r)
		if err != nil {
			c.readErr = err
			close(c.closed)
			return
		}
		switch {
		case m.Method != "" && m.ID != nil:
			go c.serve(m)
		case m.Method != "":
			if c.h.notify != nil {
				c.h.notify(m.Method, m.Params)
			}
		default:
			c.mu.Lock()
			ch := c.pending[string(m.ID)]
			delete(c.pending, string(m.ID))
			c.mu.Unlock()
			if ch != nil {
				ch <- m
			}
		}
	}
}

func (c *conn) serve(m *message) {
	var result any
	var err error
	if c.h.request != nil {
		result, err = c.h.request(m.Method, m.Params)
	}
	resp := map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": result}
	if err != nil {
		resp = map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": &responseError{Code: -32603, Message: err.Error()}}
	}
	_ = c.send(resp)
}

// call は要求を送り、応答の result を out に読み込む。
func (c *conn) call(ctx context.Context, method string, params, out any) error {
	c.mu.Lock()
	c.nextID++
	n := c.nextID
	id := strconv.Itoa(n)
	ch := make(chan *message, 1)
	c.pending[id] = ch
	c.mu.Unlock()

	if err := c.send(map[string]any{"jsonrpc": "2.0", "id": n, "method": method, "params": params}); err != nil {
		c.forget(id)
		return fmt.Errorf("%s: %w", method, err)
	}
	select {
	case m := <-ch:
		if m.Error != nil {
			return fmt.Errorf("%s: %w", method, m.Error)
		}
		if out == nil || len(m.Result) == 0 {
			return nil
		}
		if err := json.Unmarshal(m.Result, out); err != nil {
			return fmt.Errorf("%s: decode the result: %w", method, err)
		}
		return nil
	case <-c.closed:
		return fmt.Errorf("%s: %w: %v", method, errClosed, c.readErr)
	case <-ctx.Done():
		c.forget(id)
		// 待つのをやめた要求は、サーバーにも取り消しを伝える（gopls は重い問い合わせを途中でやめる）。
		_ = c.notify("$/cancelRequest", map[string]any{"id": n})
		return fmt.Errorf("%s: %w", method, ctx.Err())
	}
}

func (c *conn) forget(id string) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

// notify は通知を送る。
func (c *conn) notify(method string, params any) error {
	return c.send(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

func (c *conn) close() error { return c.w.Close() }
