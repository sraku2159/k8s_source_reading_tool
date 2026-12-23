package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"

	"kaidoku-review/internal/claims"
	"kaidoku-review/internal/diff"
	"kaidoku-review/internal/lens"
	"kaidoku-review/internal/rule"
)

// plan は、prepare が決めて ask が使うもの。
type plan struct {
	Commit  string         `json:"commit"`
	Lenses  []lens.Lens    `json:"lenses"`
	Omitted map[string]int `json:"omitted"` // 視点の ID から、差分の全部は渡さないファイルの数
	Notes   []rule.Note    `json:"notes"`
}

// limits は、視点ごとに渡すもののバイト数の上限。diff は差分、pack は抜き出すまわりのもの。PR 1本の平均が約 4 万トークンに
// なるように決めた（docs/development/review.md）。
var limits = map[lens.Lens]struct{ diff, pack int }{
	lens.Failure:  {20_000, 10_000},
	lens.Contract: {20_000, 10_000},
	lens.UI:       {20_000, 14_000},
	lens.Claims:   {16_000, 0},
}

// reviewed は、差分のファイル（lens.Diff）ごとの、モデルに渡すもの。Claims は claims.Collect が決める。Go は lens.Reviewable
// より広く、eBPF の C を含む。画面は lens.ReviewableUI と同じ。
var reviewed = map[string][]string{
	lens.Failure.Diff(): {"*.go", "*.c", ":!*_test.go", ":!*.pb.go", ":!internal/gen", ":!experiments", ":!*/testdata/*"},
	lens.UI.Diff():      {"ui/src/*.ts", "ui/src/*.tsx", ":!*.test.ts", ":!*.test.tsx", ":!ui/src/gen", ":!ui/src/testing"},
}

func prText(title, body string) string { return "## " + title + "\n\n" + body + "\n" }

// prepare は、repo（PR のマージの commit）の差分から視点を選び、work にモデルが読むファイルを作る。
func prepare(ctx context.Context, repo, work, pack, commit, pr string) error {
	if commit == "" {
		return errors.New("HEAD_SHA がありません")
	}
	if err := os.MkdirAll(work, 0o755); err != nil {
		return err
	}
	text, err := gitDiff(ctx, repo)
	if err != nil {
		return err
	}
	files := diff.Parse(string(text))
	src := filepath.Join(work, "src")
	if err := export(ctx, repo, src); err != nil {
		return err
	}
	p := plan{Commit: commit, Lenses: lens.Select(files, pr), Omitted: map[string]int{}, Notes: rule.Check(src, files)}
	if err := gather(ctx, repo, work, pack, pr, files, &p); err != nil {
		return err
	}
	j, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if err := os.WriteFile(planFile(work), j, 0o644); err != nil {
		return err
	}
	fmt.Printf("動かす視点: %v、機械の検査: %v\n", p.Lenses, p.Notes)
	return setOutput("lenses", strconv.Itoa(len(p.Lenses)))
}

func planFile(work string) string { return filepath.Join(work, "..", filepath.Base(work)+"-plan.json") }

// gather は、視点ごとにモデルが読むファイルを work に作り、全部は渡さないファイルの数を p に書く。
func gather(ctx context.Context, repo, work, pack, pr string, changed []diff.File, p *plan) error {
	src := filepath.Join(work, "src")
	files := map[string]string{"pr.md": pr}
	for _, l := range p.Lenses {
		if l == lens.Claims {
			for _, m := range claims.Missing(src) {
				fmt.Printf("::warning::抜き出す決まりの文が見つかりません。.github/review/internal/claims の Clauses を直してください: %s\n", m)
			}
			c := claims.Collect(src, changed, pr, limits[l].diff)
			files[l.ID+".md"], files[l.Diff()], p.Omitted[l.ID] = c.Rules, c.Diff, len(c.Omitted)
			continue
		}
		short, err := gitDiff(ctx, repo, reviewed[l.Diff()]...)
		if err != nil {
			return err
		}
		full, err := gitDiff(ctx, repo, append([]string{"-W", "--"}, reviewed[l.Diff()]...)...)
		if err != nil {
			return err
		}
		text, omitted := fit(l, diff.Parse(string(full)), diff.Parse(string(short)), limits[l].diff)
		files[l.Diff()], p.Omitted[l.ID] = text, len(omitted)
		// pack が読む差分は、モデルに見せないので、work の外に置く。
		packDiff := planFile(work) + ".diff"
		if err := os.WriteFile(packDiff, short, 0o644); err != nil {
			return err
		}
		cmd := exec.CommandContext(ctx, pack, src, packDiff, l.ID, strconv.Itoa(limits[l].pack))
		// 手元と同じ結果にするため、環境を決めておく。CGO を切り、ソースの読み取りでほかのプログラムを動かさない。
		cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0", "GOTOOLCHAIN=local")
		around, err := output(cmd)
		if err != nil {
			return err
		}
		files[l.ID+".md"] = string(around)
	}
	for name, s := range files {
		if err := os.WriteFile(filepath.Join(work, name), []byte(s), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// fit は、視点に関係の深いファイルから順に、変えた関数の全体（full）を limit バイトまで選ぶ。全体では入らないファイルは、変えた行の
// 前後（short）にする。
func fit(l lens.Lens, full, short []diff.File, limit int) (string, []string) {
	around := map[string]diff.File{}
	for _, f := range short {
		around[f.Name] = f
	}
	score := func(f diff.File) int { return l.Score(around[f.Name]) }
	slices.SortStableFunc(full, func(a, b diff.File) int { return cmp.Compare(score(b), score(a)) })
	left := limit
	for i, f := range full {
		if len(f.Text) > left {
			full[i] = around[f.Name]
		}
		left -= min(left, len(full[i].Text))
	}
	return diff.Fit(full, limit)
}

// gitDiff は、マージの commit の1つ目の親（ベース）からの差分を返す。
func gitDiff(ctx context.Context, repo string, args ...string) ([]byte, error) {
	if len(args) > 0 && args[0] != "-W" {
		args = append([]string{"--"}, args...)
	}
	return output(exec.CommandContext(ctx, "git", append([]string{"-C", repo, "-c", "diff.noprefix=false", "-c", "diff.mnemonicPrefix=false",
		"diff", "--no-ext-diff", "--no-textconv", "--no-color", "HEAD^1", "HEAD"}, args...)...))
}

// export は、repo の HEAD のソースを dir に取り出す。.git は入れない。ソースの外を指せるシンボリックリンクは消す。
func export(ctx context.Context, repo, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tar, err := output(exec.CommandContext(ctx, "git", "-C", repo, "archive", "--format=tar", "HEAD"))
	if err != nil {
		return err
	}
	x := exec.CommandContext(ctx, "tar", "-x", "-C", dir)
	x.Stdin = bytes.NewReader(tar)
	if _, err := output(x); err != nil {
		return err
	}
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type()&fs.ModeSymlink != 0 {
			return os.Remove(p)
		}
		return err
	})
}

// output は、cmd の標準出力を返す。失敗したら、標準エラーを誤りに入れる。
func output(cmd *exec.Cmd) ([]byte, error) {
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s: %w: %s", filepath.Base(cmd.Path), err, bytes.TrimSpace(stderr.Bytes()))
	}
	return out, nil
}
