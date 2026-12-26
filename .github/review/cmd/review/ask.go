package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"kaidoku-review/internal/answer"
	"kaidoku-review/internal/lens"
	"kaidoku-review/internal/record"
)

const (
	maxTokens  = 65_000 // 1つの視点の上限。起動の分（約5千）を含む
	maxUSD     = "0.40" // 1つの視点の上限。API の値段に直した目安で、請求はされない。トークンの上限が効かなかったときの備え
	askTimeout = 10 * time.Minute
	maxTest    = 12_000 // テストの長さの上限（バイト）。ジョブの出力に収めるため
)

// claude は、Claude Code の動かし方。
type claude struct{ model, goroot, token string }

// ask は、prepare が選んだ視点を並べて動かし、候補をジョブの出力 review に、動かすテストの数を tests に書く。
// 視点が最後まで動かなくてもエラーにせず、結果に書く（publish が PR に知らせる）。
func ask(ctx context.Context, work, lensDir string, c claude) error {
	j, err := os.ReadFile(planFile(work))
	if err != nil {
		return err
	}
	var p plan
	if err := json.Unmarshal(j, &p); err != nil {
		return err
	}
	texts := map[string]string{}
	all := []string{}
	names := []string{"common"}
	for _, l := range lens.All {
		names = append(names, l.ID)
	}
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join(lensDir, n+".md"))
		if err != nil {
			return err
		}
		texts[n] = string(b)
		all = append(all, string(b))
	}
	r := record.Review{Commit: p.Commit, Prompt: lens.Version(all...), Runs: make([]record.Run, len(p.Lenses)), NotRun: []string{}, UnreadGo: p.UnreadGo, Unseen: p.Unseen, Notes: p.Notes}
	for _, l := range lens.All {
		if !slices.Contains(p.Lenses, l) {
			r.NotRun = append(r.NotRun, l.ID)
		}
	}
	var wg sync.WaitGroup
	models := make([]string, len(p.Lenses))
	for i, l := range p.Lenses {
		wg.Go(func() {
			s, err := c.run(ctx, work, l.Prompt(texts[l.ID], texts["common"], work))
			models[i] = s.Model
			r.Runs[i] = c.result(l, s, err, work)
			r.Runs[i].Omitted, r.Runs[i].Coverage = p.Omitted[l.ID], p.Coverage[l.ID]
		})
	}
	wg.Wait()
	for _, m := range models {
		if m != "" {
			r.Model = m
		}
	}
	return emit(r)
}

// emit は、結果をジョブの出力に書く。
func emit(r record.Review) error {
	tests := 0
	for _, run := range r.Runs {
		fmt.Printf("%s: 候補 %d件、%d トークン %s\n", run.Lens, len(run.Findings), run.Tokens, run.Error)
		for _, f := range run.Findings {
			if f.Check == record.Pending {
				tests++
			}
		}
	}
	s, err := record.Pack(r)
	if err != nil {
		return err
	}
	return errors.Join(setOutput("review", s), setOutput("tests", strconv.Itoa(tests)))
}

// run は、claude を1回動かす。読み取りの道具だけを渡し、work と GOROOT の外は読ませない。上限を超えたら止める。
func (c claude) run(ctx context.Context, work, prompt string) (*answer.Stream, error) {
	s := &answer.Stream{}
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	args := []string{"-p", "--model", c.model, "--safe-mode", "--strict-mcp-config", "--tools", "Read,Grep,Glob", "--permission-prompts", "none",
		"--no-session-persistence", "--max-budget-usd", maxUSD, "--output-format", "stream-json", "--verbose"}
	if c.goroot != "" {
		args = append(args, "--add-dir", c.goroot)
	}
	cmd := exec.CommandContext(ctx, "claude", args...)
	cmd.Dir = work
	// ジョブのほかの値は渡さない。
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "CLAUDE_CODE_OAUTH_TOKEN=" + c.token}
	cmd.Stdin = strings.NewReader(prompt)
	cmd.WaitDelay = 10 * time.Second
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return s, err
	}
	if err := cmd.Start(); err != nil {
		return s, err
	}
	over := false
	lines := bufio.NewReader(out)
	for {
		line, err := lines.ReadBytes('\n')
		s.Add(line)
		if s.Tokens > maxTokens && !over {
			over = true
			cancel()
		}
		if err != nil {
			break
		}
	}
	err = cmd.Wait()
	switch {
	case over:
		return s, fmt.Errorf("トークンの上限（%d）を超えたので止めました", maxTokens)
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return s, fmt.Errorf("時間の上限（%s）を超えたので止めました", askTimeout)
	case err != nil && s.Model == "":
		return s, fmt.Errorf("claude を始められませんでした（%w）%s", err, stderr.String())
	}
	return s, nil
}

// result は、claude の返事を、確かめる前の結果にする。
func (c claude) result(l lens.Lens, s *answer.Stream, err error, work string) record.Run {
	run := record.Run{Lens: l.ID, Tokens: s.Tokens, USD: s.USD, Given: given(l, s, work), Findings: []record.Finding{}}
	var fs []answer.Finding
	if err == nil {
		fs, err = s.Findings()
	}
	if err != nil {
		run.Error = c.redact(err.Error())
		return run
	}
	texts := []string{read(filepath.Join(work, l.Diff())), read(filepath.Join(work, l.ID+".md")), read(filepath.Join(work, impactFile(l)))}
	for _, f := range run.Given {
		texts = append(texts, read(filepath.Join(work, "src", f)))
	}
	for _, f := range fs {
		d := record.Detail{When: c.redact(f.When), Result: c.redact(f.Result), Evidence: c.redact(f.Evidence), Rule: c.redact(f.Rule), Test: c.redact(f.Test), WhyNoTest: c.redact(f.WhyNoTest)}
		check, grounded := firstCheck(f), answer.Grounded(f.Evidence, texts...)
		if l == lens.Claims {
			check, grounded = quoted(f, work, texts)
		}
		run.Findings = append(run.Findings, record.Finding{File: relative(f.File, work), Check: check, Grounded: grounded, Detail: d})
	}
	return run
}

// quoted は、文を確かめる視点の指摘に、決まりか合わなくなった文と、差分か PR の本文の行の、両方のコピーがあるかを確かめる。
func quoted(f answer.Finding, work string, texts []string) (string, bool) {
	changed := []string{read(filepath.Join(work, "pr.md"))}
	var marked []string // モデルは、差分の行を + の付いたままコピーすることがある
	for l := range strings.SplitSeq(read(filepath.Join(work, lens.Claims.Diff())), "\n") {
		if text, ok := strings.CutPrefix(l, "+"); ok && !strings.HasPrefix(l, "+++ b/") {
			changed = append(changed, text)
			marked = append(marked, l)
		}
	}
	ok := (answer.Grounded(f.Evidence, changed...) || answer.Grounded(f.Evidence, marked...)) && answer.Grounded(f.Rule, append(texts, changed[0])...)
	if ok {
		return record.Quoted, true
	}
	return record.Ungrounded, false
}

func firstCheck(f answer.Finding) string {
	if strings.TrimSpace(f.Test) != "" && len(f.Test) <= maxTest {
		return record.Pending
	}
	return record.Unconfirmed
}

// redact は、トークンを消す。モデルはトークンを読めないが、コメントは公開されるので、念のため最後に確かめる。
func (c claude) redact(s string) string {
	if c.token == "" {
		return s
	}
	return strings.ReplaceAll(s, c.token, "***")
}

var (
	diffFile = regexp.MustCompile(`(?m)^\+\+\+ b/(\S+)`)
	packFile = regexp.MustCompile(`(?m)^### .*? ((?:internal|cmd|ui/src)/\S+?):\d+`)
)

// given は、モデルに渡したファイルと、モデルが src から読んだファイルを、リポジトリのパスで返す。
func given(l lens.Lens, s *answer.Stream, work string) []string {
	var out []string
	for _, m := range diffFile.FindAllStringSubmatch(read(filepath.Join(work, l.Diff())), -1) {
		out = append(out, m[1])
	}
	for _, m := range packFile.FindAllStringSubmatch(read(filepath.Join(work, l.ID+".md")), -1) {
		out = append(out, m[1])
	}
	for _, f := range s.Files {
		if r, ok := strings.CutPrefix(f, filepath.Join(work, "src")+"/"); ok && filepath.IsLocal(r) {
			out = append(out, r)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func relative(file, work string) string {
	return strings.TrimPrefix(strings.TrimPrefix(file, work+"/"), "src/")
}

// read は、ファイルの中身を返す。なければ空。
func read(name string) string {
	b, err := os.ReadFile(name)
	if err != nil {
		return ""
	}
	return string(b)
}
