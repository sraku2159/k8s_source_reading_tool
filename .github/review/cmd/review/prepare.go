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
	"strings"

	"kaidoku-review/internal/claims"
	"kaidoku-review/internal/diff"
	"kaidoku-review/internal/lens"
	"kaidoku-review/internal/rule"
)

// plan は、prepare が決めて ask が使うもの。
type plan struct {
	Commit   string                   `json:"commit"`
	Lenses   []lens.Lens              `json:"lenses"`
	Omitted  map[string]int           `json:"omitted"`  // 視点の ID から、差分の全部は渡さないファイルの数
	Coverage map[string]diff.Coverage `json:"coverage"` // 視点の ID から、変えた行のうち渡す分
	UnreadGo int                      `json:"unread_go"`
	Unseen   int                      `json:"unseen"` // どの視点にも渡さないファイルの数。Go のコードは UnreadGo で数える
	Notes    []rule.Note              `json:"notes"`
}

// limits は、視点ごとに渡すもののバイト数の上限。diff は差分、impact は影響範囲、pack は抜き出すまわりのもの。
// 実測と見込みのトークンは docs/development/review.md にある。
var limits = map[lens.Lens]struct{ diff, impact, pack int }{
	lens.Failure:  {21_000, 5_000, 4_000},
	lens.Contract: {21_000, 5_000, 4_000},
	lens.UI:       {24_000, 6_000, 4_000},
	lens.Claims:   {16_000, 0, 0},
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
	p := plan{Commit: commit, Lenses: lens.Select(files), Omitted: map[string]int{}, Coverage: map[string]diff.Coverage{}, Notes: rule.Check(src, files)}
	if !slices.Contains(p.Lenses, lens.Failure) && !slices.Contains(p.Lenses, lens.Contract) {
		p.UnreadGo = lens.GoCode(files)
	}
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

// impactFile は、視点 l に渡す、影響範囲（変えたものを使う、差分の外の場所）のファイルの名前を返す。
func impactFile(l lens.Lens) string { return "impact-" + l.ID + ".md" }

// gather は、視点ごとにモデルが読むファイルを work に作り、渡した分と、全部は渡さないファイルの数を p に書く。
func gather(ctx context.Context, repo, work, pack, pr string, changed []diff.File, p *plan) error {
	src := filepath.Join(work, "src")
	files := map[string]string{"pr.md": pr}
	unseen := map[string]bool{}
	for _, f := range changed {
		unseen[f.Name] = claims.Readable(f.Name) && !lens.Reviewable(f.Name)
	}
	for _, l := range p.Lenses {
		if l == lens.Claims {
			for _, m := range claims.Missing(src) {
				fmt.Printf("::warning::抜き出す決まりの文が見つかりません。.github/review/internal/claims の Clauses を直してください: %s\n", m)
			}
			c := claims.Collect(src, changed, pr, limits[l].diff)
			files[l.ID+".md"], files[l.Diff()], p.Omitted[l.ID], p.Coverage[l.ID] = c.Rules, c.Diff, len(c.Omitted), c.Coverage
			clear(unseen)
			continue
		}
		only := append([]string{"--"}, reviewed[l.Diff()]...)
		lines, err := gitDiff(ctx, repo, append([]string{"-U1"}, only...)...)
		if err != nil {
			return err
		}
		whole, err := gitDiff(ctx, repo, append([]string{"-W"}, only...)...)
		if err != nil {
			return err
		}
		parsed := diff.Parse(string(lines))
		for _, f := range parsed {
			delete(unseen, f.Name)
		}
		text, omitted := fit(l, diff.Parse(string(whole)), parsed, limits[l].diff)
		files[l.Diff()], p.Omitted[l.ID], p.Coverage[l.ID] = text, len(omitted), diff.Cover(parsed, text)
		// 影響範囲は、.proto と文書も含む、全部の差分から決める。
		all, err := gitDiff(ctx, repo, "-U0")
		if err != nil {
			return err
		}
		impact := "impact-go"
		if l == lens.UI {
			impact = "impact-ui"
		}
		if files[l.ID+".md"], err = runPack(ctx, pack, work, lines, l.ID, limits[l].pack); err != nil {
			return err
		}
		if files[impactFile(l)], err = runPack(ctx, pack, work, all, impact, limits[l].impact); err != nil {
			return err
		}
		if files[impactFile(l)] == "" {
			files[impactFile(l)] = "変えたものを使う、差分の外の場所は見つかりませんでした。\n"
		}
	}
	for _, u := range unseen {
		if u {
			p.Unseen++
		}
	}
	for name, s := range files {
		if err := os.WriteFile(filepath.Join(work, name), []byte(s), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// runPack は、cmd/pack に、差分 text から what を limit バイトまで抜き出させる。
func runPack(ctx context.Context, pack, work string, text []byte, what string, limit int) (string, error) {
	// pack が読む差分は、モデルに見せないので、work の外に置く。
	name := planFile(work) + ".diff"
	if err := os.WriteFile(name, text, 0o644); err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, pack, filepath.Join(work, "src"), name, what, strconv.Itoa(limit))
	// 手元と同じ結果にするため、環境を決めておく。CGO を切り、ソースの読み取りでほかのプログラムを動かさない。
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0", "GOTOOLCHAIN=local")
	out, err := output(cmd)
	return string(out), err
}

// fit は、まず全部のファイルの変えた行 lines を limit バイトまでに分け合って入れ、残りで、視点に関係の深いファイルから順に、変えた関数の
// 全体 whole に替える。全部は渡さないファイルの名前を、文の最後に書き、2つ目にも返す。
func fit(l lens.Lens, whole, lines []diff.File, limit int) (string, []string) {
	parts, omitted := diff.Share(lines, limit, l.Score)
	note := omittedNote(omitted)
	for room := limit; room+len(note) > limit; note = omittedNote(omitted) {
		room = limit - len(note)
		parts, omitted = diff.Share(lines, room, l.Score)
	}
	left := limit - len(note)
	for _, p := range parts {
		left -= len(p)
	}
	full := map[string]string{}
	for _, f := range whole {
		full[f.Name] = f.Text
	}
	order := make([]int, len(lines))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(l.Score(lines[b]), l.Score(lines[a])) })
	for _, i := range order {
		name := lines[i].Name
		if more := len(full[name]) - len(parts[i]); more > 0 && more <= left && !slices.Contains(omitted, name) {
			parts[i], left = full[name], left-more
		}
	}
	return strings.Join(parts, "") + note, omitted
}

// maxOmitted は、全部は入りきらなかったファイルのうち、名前を書く数。
const maxOmitted = 30

func omittedNote(names []string) string {
	if len(names) == 0 {
		return ""
	}
	more := ""
	if n := len(names) - maxOmitted; n > 0 {
		names, more = names[:maxOmitted], fmt.Sprintf("、ほか %d 個", n)
	}
	return "\n# 全部は入りきらなかったファイル: " + strings.Join(names, "、") + more + "\n"
}

// gitDiff は、マージの commit の1つ目の親（ベース）からの差分を返す。
func gitDiff(ctx context.Context, repo string, args ...string) ([]byte, error) {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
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

// output は、cmd の標準出力を返す。失敗したら、標準エラーをエラーに入れる。
func output(cmd *exec.Cmd) ([]byte, error) {
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s: %w: %s", filepath.Base(cmd.Path), err, bytes.TrimSpace(stderr.Bytes()))
	}
	return out, nil
}
