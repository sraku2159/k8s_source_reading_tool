package answer

import (
	"strings"
	"testing"
)

func stream(lines ...string) *Stream {
	s := &Stream{}
	for _, l := range lines {
		s.Add([]byte(l))
	}
	return s
}

const (
	start = `{"type":"system","subtype":"init","model":"claude-sonnet-x"}`
	user  = `{"type":"user","message":{"content":"文字列"}}`
	turn  = `{"type":"assistant","message":{"usage":{"input_tokens":5,"cache_creation_input_tokens":100,"cache_read_input_tokens":1000,"output_tokens":3},"content":[{"type":"tool_use","name":"Read","input":{"file_path":"/w/func.diff"}}]}}`
)

func result(text string) string {
	return `{"type":"result","subtype":"success","is_error":false,"result":` + text + `,"total_cost_usd":0.12,"usage":{"output_tokens":400}}`
}

func TestStream(t *testing.T) {
	s := stream(start, user, "JSON でない行", turn, result(`"[]"`))
	fs, err := s.Findings()
	if err != nil || len(fs) != 0 {
		t.Fatalf("Findings = %v, %v", fs, err)
	}
	if s.Model != "claude-sonnet-x" || s.Tokens != 1505 || s.USD != 0.12 || len(s.Files) != 1 {
		t.Errorf("読んだ値が違います: %+v", s)
	}
}

// 終わっていないレビューを「指摘なし」と読まない。
func TestUnfinishedIsNotEmpty(t *testing.T) {
	for name, s := range map[string]*Stream{
		"何も出ない":   stream(),
		"途中で切れた":  stream(start, turn),
		"ログインの失敗": stream(start, `{"type":"result","subtype":"success","is_error":true,"result":"Invalid token"}`),
		"費用の上限":   stream(start, turn, `{"type":"result","subtype":"error_max_budget_usd","is_error":false}`),
		"文だけの返事":  stream(start, turn, result(`"問題は見つかりませんでした。"`)),
		"空の返事":    stream(start, turn, result(`""`)),
		"null":    stream(start, turn, result(`"null"`)),
		"条件がない":   stream(start, turn, result(`"[{\"file\":\"a.go:1\"}]"`)),
	} {
		if fs, err := s.Findings(); err == nil {
			t.Errorf("%s: 誤りになりません（%v）", name, fs)
		}
	}
}

func TestParse(t *testing.T) {
	const one = `[{"file":"a.go:1","when":"w","result":"r","evidence":"e","test":"// internal/a\nx := ` + "`" + "\\n```\\n" + "`" + `"}]`
	for name, text := range map[string]string{
		"配列だけ":     one,
		"囲みと前後の文":  "確かめました。\n\n```json\n" + one + "\n```\n\n[]の件は以上です。",
		"囲みなしの前の文": "候補は [1] です。\n" + one,
	} {
		fs, err := parse(text)
		if err != nil || len(fs) != 1 || fs[0].File != "a.go:1" || !strings.Contains(fs[0].Test, "```") {
			t.Errorf("%s: parse = %+v, %v", name, fs, err)
		}
	}
	if fs, err := parse("```json\n[]\n```"); err != nil || len(fs) != 0 {
		t.Errorf("空の配列: %v, %v", fs, err)
	}
}

func TestGrounded(t *testing.T) {
	src := "func f() {\n\tif next, err := again(ctx); err == nil {\n\t}\n}"
	for evidence, want := range map[string]bool{
		"a.go:171 `if next, err := again(ctx); err == nil {` と": true,
		"a.go:171 `if next,  err := again(ctx);`":               true,
		"a.go:171 `if next, err := other(ctx); err == nil {`":   false,
		"if next, err := again(ctx); err == nil { （囲みがない）":      false,
		"`internal/adapter/a.go:171`":                           false,
		"`err`":                                                 false,
	} {
		if got := Grounded(evidence, src, "internal/adapter/a.go:171"); got != want {
			t.Errorf("Grounded(%q) = %v、期待は %v", evidence, got, want)
		}
	}
}
