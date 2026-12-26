// Package answer は、claude の stream-json の出力から、返事と使ったトークンを読む。
package answer

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Finding は、モデルが出した指摘の候補。
type Finding struct {
	File      string `json:"file"`
	When      string `json:"when"`
	Result    string `json:"result"`
	Evidence  string `json:"evidence"`
	Rule      string `json:"rule"` // 決まりか、合わなくなった文の引用（lens.Claims だけ）
	Test      string `json:"test"`
	WhyNoTest string `json:"why_no_test"`
}

// Stream は、stream-json を1行ずつ読んだ途中の状態。
type Stream struct {
	Model  string
	Files  []string // Read で読んだファイル
	Tokens int      // 最後のやり取りに入った分と、出力の合計。起動の分（約5千）を含む
	USD    float64  // API の値段での目安
	input  int      // 最後のやり取りに入った分
	done   bool
	failed string
	text   string
}

type usage struct {
	Input  int `json:"input_tokens"`
	Create int `json:"cache_creation_input_tokens"`
	Read   int `json:"cache_read_input_tokens"`
	Output int `json:"output_tokens"`
}

type event struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	Model   string `json:"model"`
	Message struct {
		Usage   usage `json:"usage"`
		Content []struct {
			Type  string `json:"type"`
			Name  string `json:"name"`
			Input struct {
				FilePath string `json:"file_path"`
			} `json:"input"`
		} `json:"content"`
	} `json:"message"`
	IsError bool    `json:"is_error"`
	Result  string  `json:"result"`
	Usage   usage   `json:"usage"`
	USD     float64 `json:"total_cost_usd"`
}

// Add は、出力の1行を読み足す。JSON でない行は読み飛ばす。
func (s *Stream) Add(line []byte) {
	var e event
	if json.Unmarshal(line, &e) != nil {
		// user の content は文字列のこともある。使うのは下の3種類だけなので、読めなくてよい。
		return
	}
	switch {
	case e.Type == "system" && e.Subtype == "init":
		s.Model = e.Model
	case e.Type == "assistant":
		u := e.Message.Usage
		s.input = u.Input + u.Create + u.Read
		s.Tokens = s.input + u.Output
		for _, c := range e.Message.Content {
			if c.Name == "Read" && c.Input.FilePath != "" {
				s.Files = append(s.Files, c.Input.FilePath)
			}
		}
	case e.Type == "result":
		s.done, s.text, s.USD = true, e.Result, e.USD
		s.Tokens = s.input + e.Usage.Output
		if e.IsError || e.Subtype != "success" {
			s.failed = strings.TrimSpace(e.Subtype + " " + firstLine(e.Result))
		}
	}
}

// Findings は、読み終えた返事から指摘を取り出す。最後まで動かなかったときと、返事を読めないときはエラーを返す
// （「指摘なし」と取り違えないため）。
func (s *Stream) Findings() ([]Finding, error) {
	if !s.done {
		return nil, errors.New("最後まで動きませんでした")
	}
	if s.failed != "" {
		return nil, fmt.Errorf("モデルがエラーで終わりました（%s）", s.failed)
	}
	return parse(s.text)
}

var fence = regexp.MustCompile("(?s)```(?:json)?[ \t]*\n(.*?)\n[ \t]*```[ \t]*(?:\n|$)")

// parse は、返事の中の JSON の配列を読む。モデルは、配列を ```json で囲んだり、前後に文を付けたりする。
func parse(text string) ([]Finding, error) {
	candidates := []string{text}
	// test の中に ``` があると囲みの終わりを取り違えるので、囲みの始まりから読めるところまで読むものも試す。
	if i := strings.Index(text, "```json"); i >= 0 {
		candidates = append(candidates, text[i+len("```json"):])
	}
	for _, m := range fence.FindAllStringSubmatch(text, -1) {
		candidates = append(candidates, m[1])
	}
	if i := strings.Index(text, "[{"); i >= 0 {
		candidates = append(candidates, text[i:])
	}
	for _, c := range candidates {
		var out []Finding
		if json.NewDecoder(strings.NewReader(c)).Decode(&out) != nil || out == nil {
			continue
		}
		for _, f := range out {
			if f.When == "" || f.Result == "" {
				return nil, errors.New("指摘に、条件か結果がありません")
			}
		}
		return out, nil
	}
	return nil, errors.New("返事から指摘の一覧を読めませんでした")
}

var span = regexp.MustCompile("`([^`]+)`")

// Grounded は、根拠の文 evidence にコピーした行のどれかが、渡したファイルの中身 given にあるかを返す。空白の違いは見ない。
func Grounded(evidence string, given ...string) bool {
	squeeze := func(s string) string { return strings.Join(strings.Fields(s), "") }
	all := squeeze(strings.Join(given, "\n"))
	for _, m := range span.FindAllStringSubmatch(evidence, -1) {
		// 短いものは、どこにでもある。パス:行だけのものは、行の引用ではない。
		if q := squeeze(m[1]); len(q) >= 12 && !location.MatchString(q) && strings.Contains(all, q) {
			return true
		}
	}
	return false
}

var location = regexp.MustCompile(`^[\w./-]+(:[\d-]+)?$`)

func firstLine(s string) string {
	l, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return l
}
