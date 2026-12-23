package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	"kaidoku-review/internal/lens"
)

// plan は、prepare が決めて ask が使うもの。
type plan struct {
	Commit string      `json:"commit"`
	Lenses []lens.Lens `json:"lenses"`
}

const (
	maxPack = 40_000  // 視点ごとに抜き出すファイルの上限のバイト数
	maxDiff = 120_000 // 変えた関数の全体を渡す上限のバイト数。超えたら、変えた行の前後だけを渡す
)

// reviewed は、差分のファイル（lens.Diff）ごとの、モデルに渡すもの。Go は lens.Reviewable より広く、eBPF の C を含む。画面は
// lens.ReviewableUI と同じ。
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
	diff, err := gitDiff(ctx, repo)
	if err != nil {
		return err
	}
	p := plan{Commit: commit, Lenses: lens.Select(string(diff))}
	j, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if err := os.WriteFile(planFile(work), j, 0o644); err != nil {
		return err
	}
	if len(p.Lenses) > 0 {
		if err := gather(ctx, repo, work, pack, pr, p.Lenses); err != nil {
			return err
		}
	}
	fmt.Printf("動かす視点: %v\n", p.Lenses)
	return setOutput("lenses", strconv.Itoa(len(p.Lenses)))
}

func planFile(work string) string { return filepath.Join(work, "..", filepath.Base(work)+"-plan.json") }

func gather(ctx context.Context, repo, work, pack, pr string, lenses []lens.Lens) error {
	src := filepath.Join(work, "src")
	if err := export(ctx, repo, src); err != nil {
		return err
	}
	files := map[string][]byte{"pr.md": []byte(pr)}
	for _, l := range lenses {
		paths := reviewed[l.Diff()]
		short, err := gitDiff(ctx, repo, paths...)
		if err != nil {
			return err
		}
		if files[l.Diff()] == nil {
			full, err := gitDiff(ctx, repo, append([]string{"-W", "--"}, paths...)...)
			if err != nil {
				return err
			}
			if len(full) > maxDiff {
				full = short
			}
			files[l.Diff()] = full
		}
		// pack が読む差分は、モデルに見せないので、work の外に置く。
		packDiff := planFile(work) + ".diff"
		if err := os.WriteFile(packDiff, short, 0o644); err != nil {
			return err
		}
		cmd := exec.CommandContext(ctx, pack, src, packDiff, l.ID, strconv.Itoa(maxPack))
		// 手元と同じ結果にするため、環境を決めておく。CGO を切り、ソースの読み取りでほかのプログラムを動かさない。
		cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0", "GOTOOLCHAIN=local")
		if files[l.ID+".md"], err = output(cmd); err != nil {
			return err
		}
	}
	for name, b := range files {
		if err := os.WriteFile(filepath.Join(work, name), b, 0o644); err != nil {
			return err
		}
	}
	return nil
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
