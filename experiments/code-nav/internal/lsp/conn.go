// Package lsp は、gopls を計測するための最小限の LSP のクライアントである。
// JSON-RPC 2.0 のメッセージを Content-Length の枠で読み書きする。
package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
)

type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *ResponseError  `json:"error,omitempty"`
}

// ResponseError は JSON-RPC のエラーの応答である。
type ResponseError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *ResponseError) Error() string { return fmt.Sprintf("jsonrpc error %d: %s", e.Code, e.Message) }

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
				return nil, err
			}
		}
	}
	if length < 0 {
		return nil, fmt.Errorf("missing Content-Length")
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

// Handlers はサーバーから届く通知と要求を受け取る。
type Handlers struct {
	Notify  func(method string, params json.RawMessage)
	Request func(method string, params json.RawMessage) (any, error)
}

// Conn は1つのサーバーとの接続である。
type Conn struct {
	w        io.WriteCloser
	h        Handlers
	wmu      sync.Mutex
	mu       sync.Mutex
	nextID   int
	pending  map[string]chan *message
	closed   chan struct{}
	readErr  error
	closeOne sync.Once
}

// NewConn は r から読み、w に書く接続を作り、読み込みを始める。
func NewConn(r io.Reader, w io.WriteCloser, h Handlers) *Conn {
	c := &Conn{w: w, h: h, pending: map[string]chan *message{}, closed: make(chan struct{})}
	go c.readLoop(bufio.NewReaderSize(r, 1<<20))
	return c
}

func (c *Conn) send(v any) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	return writeMessage(c.w, v)
}

func (c *Conn) readLoop(r *bufio.Reader) {
	defer c.closeOne.Do(func() { close(c.closed) })
	for {
		m, err := readMessage(r)
		if err != nil {
			c.readErr = err
			return
		}
		switch {
		case m.Method != "" && m.ID != nil:
			go c.serve(m)
		case m.Method != "":
			if c.h.Notify != nil {
				c.h.Notify(m.Method, m.Params)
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

func (c *Conn) serve(m *message) {
	var result any
	var err error
	if c.h.Request != nil {
		result, err = c.h.Request(m.Method, m.Params)
	}
	resp := map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": result}
	if err != nil {
		resp = map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": &ResponseError{Code: -32603, Message: err.Error()}}
	}
	_ = c.send(resp)
}

// Call は要求を送り、応答の result を out に読み込む。
func (c *Conn) Call(ctx context.Context, method string, params, out any) error {
	c.mu.Lock()
	c.nextID++
	n := c.nextID
	id := strconv.Itoa(n)
	ch := make(chan *message, 1)
	c.pending[id] = ch
	c.mu.Unlock()

	if err := c.send(map[string]any{"jsonrpc": "2.0", "id": n, "method": method, "params": params}); err != nil {
		return err
	}
	select {
	case m := <-ch:
		if m.Error != nil {
			return m.Error
		}
		if out == nil || len(m.Result) == 0 {
			return nil
		}
		return json.Unmarshal(m.Result, out)
	case <-c.closed:
		return fmt.Errorf("connection closed: %v", c.readErr)
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return ctx.Err()
	}
}

// Notify は通知を送る。
func (c *Conn) Notify(method string, params any) error {
	return c.send(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

// Close は書き込み側を閉じる。
func (c *Conn) Close() error { return c.w.Close() }
