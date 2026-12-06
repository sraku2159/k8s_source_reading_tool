// Package claudecli は、Claude Code の非対話モード（claude -p）で説明文を訳す。
//
// サブスクリプションのログインを使うため --bare は使えない（--bare は OAuth の認証情報を読まない）。
// 代わりに、次のフラグと環境変数で、利用者の設定や CLAUDE.md が訳文に混ざらないようにする。
// 根拠は https://code.claude.com/docs/en/cli-reference と https://code.claude.com/docs/en/headless 、
// 環境変数は https://code.claude.com/docs/en/env-vars 。
package claudecli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"

	"github.com/sraku2159/k8s_source_reading_tool/experiments/doc-translation/glossary"
	"github.com/sraku2159/k8s_source_reading_tool/experiments/doc-translation/units"
)

// Schema は StructuredOutput で受け取る JSON の形である。
const Schema = `{"type":"object","properties":{"translations":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"},"ja":{"type":"string"}},"required":["id","ja"],"additionalProperties":false}}},"required":["translations"],"additionalProperties":false}`

// isolationSettings は --settings で渡す設定。hooks を止め、claude.ai から同期するプラグインとスキルを読まない。
const isolationSettings = `{"disableAllHooks":true,"syncClaudeAiPlugins":false,"syncClaudeAiSkills":false}`

// Env は claude に足す環境変数である。CLAUDE.md と auto memory を読ませない。
var Env = []string{
	"CLAUDE_CODE_DISABLE_CLAUDE_MDS=1",
	"CLAUDE_CODE_DISABLE_AUTO_MEMORY=1",
}

// Args は1回の呼び出しの引数を返す。
func Args(model, systemPromptFile string) []string {
	return []string{
		"-p",
		"--model", model,
		// 設定ファイル（user、project、local）を1つも読まない。user の language の設定や hooks、プラグインの有効化が入らない。
		"--setting-sources", "",
		"--settings", isolationSettings,
		// 既定のシステムプロンプトを、翻訳の指示文で置き換える。
		"--system-prompt-file", systemPromptFile,
		// 組み込みのツールをすべて外す。--json-schema の StructuredOutput ツールだけが残る。
		// --disallowedTools "*" は StructuredOutput も外してしまうので使わない。
		"--tools", "",
		// .mcp.json や ~/.claude.json の MCP サーバーを読まない（--mcp-config は渡さない）。
		"--strict-mcp-config",
		"--disable-slash-commands",
		"--no-session-persistence",
		"--output-format", "json",
		"--json-schema", Schema,
		"Translate every item in the JSON from stdin.",
	}
}

// SystemPrompt は指示文の雛形に用語集を埋め込む。
func SystemPrompt(template string, g glossary.Glossary) string {
	var b strings.Builder
	b.WriteString("| 英語 | 訳語 | 使わない訳語 |\n| --- | --- | --- |\n")
	for _, e := range g {
		en := strings.NewReplacer(`(?i)`, "", `\b`, "").Replace(e.Pattern)
		var vs []string
		for _, v := range e.Variants {
			x, y, neg := strings.Cut(v, "!")
			if neg {
				v = x + "（後ろに「" + y + "」が続かないもの）"
			}
			vs = append(vs, v)
		}
		fmt.Fprintf(&b, "| %s | %s | %s |\n", en, strings.Join(e.Ja, " または "), strings.Join(vs, "、"))
	}
	return strings.ReplaceAll(template, "{{GLOSSARY}}", strings.TrimRight(b.String(), "\n"))
}

// Input は stdin に渡す JSON である。
type Input struct {
	Items []InputItem `json:"items"`
}

type InputItem struct {
	ID   string   `json:"id"`
	Text string   `json:"text"`
	Keep []string `json:"keep"`
}

// NewInput は Unit のまとまりから入力を作る。
func NewInput(batch []units.Unit) Input {
	in := Input{}
	for _, u := range batch {
		keep := u.Keep
		if keep == nil {
			keep = []string{}
		}
		in.Items = append(in.Items, InputItem{ID: u.ID, Text: u.Text, Keep: keep})
	}
	return in
}

// Result は claude -p --output-format json の出力のうち、記録に使う部分である。
// 出力には session_id なども含まれるが、記録には残さない。
type Result struct {
	Subtype          string          `json:"subtype"`
	IsError          bool            `json:"is_error"`
	DurationMs       int64           `json:"duration_ms"`
	DurationAPIMs    int64           `json:"duration_api_ms"`
	NumTurns         int             `json:"num_turns"`
	TotalCostUSD     float64         `json:"total_cost_usd"`
	Usage            json.RawMessage `json:"usage"`
	ModelUsage       json.RawMessage `json:"modelUsage"`
	StructuredOutput *struct {
		Translations []units.Translation `json:"translations"`
	} `json:"structured_output"`
	Result string `json:"result,omitempty"`
	// MaxRSS は claude のプロセスの最大の常駐メモリ（バイト）。claude の出力ではなく、こちらで測る。
	MaxRSS int64 `json:"maxRSSBytes"`
}

// maxRSSBytes は getrusage の ru_maxrss をバイトにする。macOS はバイト、Linux はキロバイトで返す。
func maxRSSBytes(v int64) int64 {
	if runtime.GOOS == "darwin" {
		return v
	}
	return v * 1024
}

// Run は claude を1回呼び、結果を返す。dir はリポジトリの外の空のディレクトリにする。
func Run(ctx context.Context, claudePath, dir, model, systemPromptFile string, in Input) (Result, []byte, error) {
	payload, err := json.Marshal(in)
	if err != nil {
		return Result{}, nil, err
	}
	cmd := exec.CommandContext(ctx, claudePath, Args(model, systemPromptFile)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), Env...)
	cmd.Stdin = bytes.NewReader(payload)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	var r Result
	if cmd.ProcessState != nil {
		if ru, ok := cmd.ProcessState.SysUsage().(*syscall.Rusage); ok {
			r.MaxRSS = maxRSSBytes(ru.Maxrss)
		}
	}
	if err := json.Unmarshal(stdout.Bytes(), &r); err != nil {
		return Result{}, stdout.Bytes(), fmt.Errorf("parse output: %v (run error: %v, stderr: %s)", err, runErr, stderr.String())
	}
	if runErr != nil {
		return r, stdout.Bytes(), fmt.Errorf("claude: %v: %s", runErr, stderr.String())
	}
	if r.IsError || r.StructuredOutput == nil {
		return r, stdout.Bytes(), fmt.Errorf("no structured output (subtype=%s): %.300s", r.Subtype, r.Result)
	}
	return r, stdout.Bytes(), nil
}

// Validate は、返った訳文が入力の id をちょうど1回ずつ含むかを確かめる。
func Validate(in Input, out []units.Translation) error {
	want := map[string]bool{}
	for _, it := range in.Items {
		want[it.ID] = true
	}
	seen := map[string]bool{}
	for _, t := range out {
		if !want[t.ID] {
			return fmt.Errorf("unknown id %q", t.ID)
		}
		if seen[t.ID] {
			return fmt.Errorf("duplicate id %q", t.ID)
		}
		seen[t.ID] = true
	}
	if len(seen) != len(want) {
		return fmt.Errorf("got %d of %d ids", len(seen), len(want))
	}
	return nil
}
