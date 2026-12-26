package gopls_test

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
)

// フェイクの gopls。テストのバイナリを KAIDOKU_FAKE_GOPLS を付けて動かすと、標準入出力で LSP を話すフェイクの gopls になる。
// 本物の gopls がない環境（CI の通常のテスト）でも、プロセスの起動、読み込みの終わりを待つこと、位置の変換、
// 作業ツリーの外の結果を除くことを確かめる。
//
//	KAIDOKU_FAKE_GOPLS=utf-8|utf-16  initialize で返す位置の数え方
//	KAIDOKU_FAKE_GOPLS_MODE=exit     initialize に答えたあと、読み込みを知らせずに終わる
//	KAIDOKU_FAKE_GOPLS_MODE=noload   読み込みの終わりを知らせない
//	KAIDOKU_FAKE_GOPLS_LOG=<file>    受け取った要求のメソッドを1行ずつ書く

const fakeEnv = "KAIDOKU_FAKE_GOPLS"

func TestMain(m *testing.M) {
	if enc := os.Getenv(fakeEnv); enc != "" {
		if err := serveFake(os.Stdin, os.Stdout, enc, os.Getenv(fakeEnv+"_MODE")); err != nil && err != io.EOF {
			fmt.Fprintln(os.Stderr, "fake gopls:", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// fakeEnvFor は、フェイクの gopls として動かすための環境変数を返す。
func fakeEnvFor(encoding, mode string) []string {
	return []string{fakeEnv + "=" + encoding, fakeEnv + "_MODE=" + mode}
}

type rpc struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
}

type fakePos struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type fakeRange struct {
	Start fakePos `json:"start"`
	End   fakePos `json:"end"`
}

type fakeLoc struct {
	URI   string    `json:"uri"`
	Range fakeRange `json:"range"`
}

// outsideURI は作業ツリーの外（標準ライブラリなど）を指す結果。Navigator は返さない。
const outsideURI = "file:///kaidoku-outside/go/src/fmt/print.go"

func serveFake(r io.Reader, w io.Writer, encoding, mode string) error {
	br := bufio.NewReader(r)
	var root string
	logf := func(string) {}
	if p := os.Getenv(fakeEnv + "_LOG"); p != "" {
		f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		defer f.Close()
		logf = func(s string) { fmt.Fprintln(f, s) }
	}
	// at は、0から数える行と、UTF-8 と UTF-16 の0から数える位置から、このフェイクの gopls の数え方の位置を返す。
	at := func(line, b8, b16 int) fakePos {
		if encoding == "utf-8" {
			return fakePos{line, b8}
		}
		return fakePos{line, b16}
	}
	loc := func(uri string, p fakePos) fakeLoc { return fakeLoc{uri, fakeRange{p, p}} }
	for {
		m, err := readFake(br)
		if err != nil {
			return err
		}
		if m.Method == "" {
			continue // window/workDoneProgress/create への応答
		}
		logf(m.Method)
		var result any
		var params struct {
			TextDocument struct {
				URI string `json:"uri"`
			} `json:"textDocument"`
			Position fakePos `json:"position"`
			RootURI  string  `json:"rootUri"`
		}
		_ = json.Unmarshal(m.Params, &params)
		nav := root + "/nav/nav.go"
		key := fmt.Sprintf("%s %d:%d", m.Method, params.Position.Line, params.Position.Character)
		if params.TextDocument.URI != "" && params.TextDocument.URI != nav {
			key = m.Method + " other"
		}
		switch m.Method {
		case "initialize":
			root = params.RootURI
			res := map[string]any{"capabilities": map[string]any{
				"positionEncoding":       encoding,
				"semanticTokensProvider": map[string]any{"full": true, "legend": fakeLegend},
			}}
			if err := writeFake(w, map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": res}); err != nil {
				return err
			}
			continue
		case "initialized":
			switch mode {
			case "exit":
				return nil
			case "noload":
				continue
			}
			if err := writeFake(w, map[string]any{"jsonrpc": "2.0", "id": 1000, "method": "window/workDoneProgress/create", "params": map[string]any{"token": "t"}}); err != nil {
				return err
			}
			for _, v := range []map[string]any{{"kind": "begin", "title": "Setting up workspace"}, {"kind": "end"}} {
				if err := writeFake(w, map[string]any{"jsonrpc": "2.0", "method": "$/progress", "params": map[string]any{"token": "t", "value": v}}); err != nil {
					return err
				}
			}
			continue
		case "exit":
			return nil
		}
		if m.ID == nil {
			continue
		}
		helloDecl := at(11, 5, 5)
		helloCall := at(16, 8, 8)
		helloInVar := at(19, 25, 21)
		switch key {
		case fmt.Sprintf("textDocument/definition %d:%d", helloCall.Line, helloCall.Character):
			// 1つだけの Location（配列でない）で返す。
			result = loc(nav, helloDecl)
		case fmt.Sprintf("textDocument/implementation %d:%d", 3, 5):
			result = []fakeLoc{loc(nav, at(7, 5, 5)), loc(outsideURI, fakePos{10, 1})}
		case fmt.Sprintf("textDocument/implementation %d:%d", 4, 1):
			result = []fakeLoc{loc(nav, at(9, 15, 15))}
		case fmt.Sprintf("textDocument/references %d:%d", helloDecl.Line, helloDecl.Character):
			result = []fakeLoc{loc(nav, helloInVar), loc(nav, helloDecl), loc(nav, helloCall), loc(nav, helloCall)}
		case fmt.Sprintf("textDocument/prepareCallHierarchy %d:%d", helloDecl.Line, helloDecl.Character):
			result = []map[string]any{{"name": "Hello", "uri": nav}}
		case "textDocument/semanticTokens/full 0:0":
			result = map[string]any{"data": fakeSemanticTokens(encoding)}
		case "callHierarchy/incomingCalls 0:0":
			result = []map[string]any{
				{"from": map[string]any{"name": "Run", "uri": nav}, "fromRanges": []fakeRange{{helloCall, helloCall}}},
				{"from": map[string]any{"name": "init", "uri": nav}, "fromRanges": []fakeRange{{helloInVar, helloInVar}}},
				{"from": map[string]any{"name": "Println", "uri": outsideURI}, "fromRanges": []fakeRange{{fakePos{3, 3}, fakePos{3, 3}}}},
			}
		default:
			result = nil
		}
		if err := writeFake(w, map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": result}); err != nil {
			return err
		}
	}
}

func readFake(r *bufio.Reader) (*rpc, error) {
	n := -1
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
			if n, err = strconv.Atoi(v); err != nil {
				return nil, err
			}
		}
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	var m rpc
	return &m, json.Unmarshal(body, &m)
}

func writeFake(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "Content-Length: %d\r\n\r\n%s", len(b), b)
	return err
}

// fakeLegend は、フェイクの gopls が返す semantic tokens の値の意味。本物の gopls と同じく、頼まれていない種類
// （operator）も legend には入れる。
var fakeLegend = map[string]any{
	"tokenTypes":     []string{"namespace", "type", "parameter", "variable", "function", "keyword", "operator"},
	"tokenModifiers": []string{"definition", "readonly", "static"},
}

// fakeSemanticToken は、0から数える行と位置（UTF-8 と UTF-16）、長さ（UTF-8 と UTF-16）、fakeLegend の種類の番号と
// 修飾子のビット。
type fakeSemanticToken struct{ line, b8, b16, len8, len16, typ, mods int }

// fakeSemanticTokens は、navGo の語の一部を、gopls の相対の形（5つずつ）で返す。行と列は fixture_test.go の
// tokenCases に合わせる。
func fakeSemanticTokens(encoding string) []uint32 {
	tokens := []fakeSemanticToken{
		{0, 0, 0, 7, 7, 5, 0},    // package
		{0, 8, 8, 3, 3, 0, 0},    // nav
		{11, 0, 0, 4, 4, 5, 0},   // func
		{11, 5, 5, 5, 5, 4, 1},   // Hello（definition）
		{11, 11, 11, 1, 1, 2, 1}, // g
		{11, 13, 13, 7, 7, 1, 0}, // Greeter
		{19, 4, 4, 6, 2, 3, 5},   // 挨拶（definition、static）
		{19, 12, 8, 3, 3, 3, 5},  // msg
		{19, 16, 12, 1, 1, 6, 0}, // =（operator）
		{19, 18, 14, 3, 3, 4, 0}, // Run
	}
	var data []uint32
	prevLine, prevChar := 0, 0
	for _, t := range tokens {
		char, length := t.b16, t.len16
		if encoding == "utf-8" {
			char, length = t.b8, t.len8
		}
		deltaChar := char
		if t.line == prevLine {
			deltaChar = char - prevChar
		}
		data = append(data, uint32(t.line-prevLine), uint32(deltaChar), uint32(length), uint32(t.typ), uint32(t.mods))
		prevLine, prevChar = t.line, char
	}
	return data
}
