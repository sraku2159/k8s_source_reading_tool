// goplsoverlay は、ディスクのファイルとは違う中身を textDocument/didChange で gopls に渡したとき、定義へのジャンプが
// 渡した中身（書き換えのあと）の行を返すかを確かめる（docs/experiments/0026-source-edit.md）。
//
// 使い方: goplsoverlay <gopls> <モジュールのディレクトリ> <ファイル> <書き換えたあとの中身のファイル> <行> <列>
// 行と列は、書き換えたあとの中身での呼び出しの位置（1から数える。列はバイト。ASCII の行で使う）。
// 定義の位置を、ディスクの中身のまま問い合わせたときと、書き換えた中身を didOpen で渡したときの2回出す。
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

type conn struct {
	w  io.Writer
	r  *bufio.Reader
	id int
}

func (c *conn) send(msg map[string]any) {
	msg["jsonrpc"] = "2.0"
	b, _ := json.Marshal(msg)
	fmt.Fprintf(c.w, "Content-Length: %d\r\n\r\n%s", len(b), b)
}

func (c *conn) read() map[string]any {
	n := 0
	for {
		line, err := c.r.ReadString('\n')
		if err != nil {
			panic(err)
		}
		line = strings.TrimSpace(line)
		if line == "" {
			break
		}
		if v, ok := strings.CutPrefix(line, "Content-Length: "); ok {
			n, _ = strconv.Atoi(v)
		}
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(c.r, b); err != nil {
		panic(err)
	}
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

// call は要求を送り、同じ id の応答を返す。途中で来た通知と、サーバーからの要求（応答に null を返す）は読み飛ばす。
func (c *conn) call(method string, params any) any {
	c.id++
	id := c.id
	c.send(map[string]any{"id": id, "method": method, "params": params})
	for {
		m := c.read()
		if m["method"] != nil && m["id"] != nil {
			c.send(map[string]any{"id": m["id"], "result": nil})
			continue
		}
		if v, ok := m["id"].(float64); ok && int(v) == id && m["method"] == nil {
			return m["result"]
		}
	}
}

func main() {
	gopls, root, file, edited := os.Args[1], os.Args[2], os.Args[3], os.Args[4]
	line, _ := strconv.Atoi(os.Args[5])
	col, _ := strconv.Atoi(os.Args[6])
	root, _ = filepath.Abs(root)
	file, _ = filepath.Abs(file)
	uri := "file://" + file

	cmd := exec.Command(gopls)
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		panic(err)
	}
	c := &conn{w: in, r: bufio.NewReader(out)}
	c.call("initialize", map[string]any{"processId": os.Getpid(), "rootUri": "file://" + root, "capabilities": map[string]any{}})
	c.send(map[string]any{"method": "initialized", "params": map[string]any{}})

	disk, _ := os.ReadFile(file)
	newText, _ := os.ReadFile(edited)
	pos := map[string]any{"line": line - 1, "character": col - 1}
	query := func(label string) {
		r := c.call("textDocument/definition", map[string]any{"textDocument": map[string]any{"uri": uri}, "position": pos})
		b, _ := json.Marshal(r)
		fmt.Printf("%s: %s\n", label, b)
	}

	// 1回目: ディスクの中身で開く（今の adapter/codenavigator/gopls と同じ）。位置は書き換えたあとの中身のものなので、
	// ディスクの中身では別の場所を指すか、何も返らない。
	c.send(map[string]any{"method": "textDocument/didOpen", "params": map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "go", "version": 1, "text": string(disk)}}})
	query("disk")
	// 2回目: 書き換えたあとの中身を didChange で渡す（ディスクのファイルは変えない）。
	c.send(map[string]any{"method": "textDocument/didChange", "params": map[string]any{"textDocument": map[string]any{"uri": uri, "version": 2}, "contentChanges": []any{map[string]any{"text": string(newText)}}}})
	query("edited")
	c.call("shutdown", nil)
	c.send(map[string]any{"method": "exit"})
	_ = cmd.Wait()
}
