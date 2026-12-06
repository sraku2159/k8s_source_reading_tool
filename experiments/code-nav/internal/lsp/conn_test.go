package lsp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"
)

func TestWriteAndReadMessage(t *testing.T) {
	var buf bytes.Buffer
	if err := writeMessage(&buf, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "x"}); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(buf.Bytes(), []byte("Content-Length: ")) {
		t.Fatalf("header missing: %q", buf.String())
	}
	msg, err := readMessage(bufio.NewReader(&buf))
	if err != nil {
		t.Fatal(err)
	}
	if msg.Method != "x" || string(msg.ID) != "1" {
		t.Fatalf("got %+v", msg)
	}
}

// fakeServer は、要求に同じ params を result として返し、
// 要求の前に通知とサーバーからの要求を1つずつ送る。
func fakeServer(t *testing.T, in io.Reader, out io.Writer) {
	r := bufio.NewReader(in)
	for {
		msg, err := readMessage(r)
		if err != nil {
			return
		}
		if msg.Method == "" || msg.ID == nil {
			continue // 応答と通知は読み捨てる
		}
		_ = writeMessage(out, map[string]any{"jsonrpc": "2.0", "method": "$/progress", "params": map[string]any{"token": "t"}})
		_ = writeMessage(out, map[string]any{"jsonrpc": "2.0", "id": "s1", "method": "workspace/configuration", "params": map[string]any{}})
		_ = writeMessage(out, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": msg.Params})
	}
}

func TestCallRoutesResponsesNotificationsAndServerRequests(t *testing.T) {
	cr, sw := io.Pipe()
	sr, cw := io.Pipe()
	go fakeServer(t, sr, sw)

	notified := make(chan string, 1)
	served := make(chan string, 1)
	c := NewConn(cr, cw, Handlers{
		Notify: func(method string, _ json.RawMessage) { notified <- method },
		Request: func(method string, _ json.RawMessage) (any, error) {
			served <- method
			return nil, nil
		},
	})
	defer c.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var got map[string]int
	if err := c.Call(ctx, "echo", map[string]int{"a": 1}, &got); err != nil {
		t.Fatal(err)
	}
	if got["a"] != 1 {
		t.Fatalf("result = %v", got)
	}
	if m := <-notified; m != "$/progress" {
		t.Fatalf("notification = %q", m)
	}
	if m := <-served; m != "workspace/configuration" {
		t.Fatalf("server request = %q", m)
	}
}
