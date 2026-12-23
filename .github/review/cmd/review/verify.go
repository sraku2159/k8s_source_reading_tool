package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"

	"kaidoku-review/internal/record"
	"kaidoku-review/internal/sandbox"
)

// goLine と nodeLine は、PR のソースの go.mod と mise.toml の、テストを動かすバージョン。
var (
	goLine   = regexp.MustCompile(`(?m)^go (\d+\.\d+\.\d+)$`)
	nodeLine = regexp.MustCompile(`(?m)^node = "(\d+\.\d+\.\d+)"$`)
)

// verify は、候補に付いたテストを隔離したコンテナで動かし、結果を入れたレビューをジョブの出力 review に書く。
func verify(ctx context.Context, repo, work, packed string) error {
	r, err := record.Unpack(packed)
	if err != nil {
		return err
	}
	src := filepath.Join(work, "src")
	if err := export(ctx, repo, src); err != nil {
		return err
	}
	box := sandbox.Runner{Src: src, Modules: filepath.Join(work, "mod"), Cache: filepath.Join(work, "cache")}
	if err := setUp(ctx, &box, r); err != nil {
		return err
	}
	for i, run := range r.Runs {
		for j, f := range run.Findings {
			if f.Check != record.Pending {
				continue
			}
			o, out := box.Run(ctx, f.Detail.Test)
			fmt.Printf("== %s: %s\n%s\n-- テスト\n%s\n", f.File, o, out, f.Detail.Test)
			r.Runs[i].Findings[j].Check, r.Runs[i].Findings[j].Detail.Output = string(o), out
		}
	}
	return emit(r)
}

// setUp は、待っているテストの種類に合わせて、動かすイメージと、ネットワークの要るものを用意する。ここでは PR のコードは動かない。
func setUp(ctx context.Context, box *sandbox.Runner, r record.Review) error {
	needGo, needUI := false, false
	for _, run := range r.Runs {
		for _, f := range run.Findings {
			if at, err := sandbox.Place(f.Detail.Test); err == nil && f.Check == record.Pending {
				needGo, needUI = needGo || !at.UI(), needUI || at.UI()
			}
		}
	}
	if needGo {
		m := goLine.FindStringSubmatch(read(filepath.Join(box.Src, "go.mod")))
		if m == nil {
			return errors.New("go.mod に Go のバージョン（1.2.3 の形）がありません")
		}
		box.GoImage = "golang:" + m[1]
		for _, d := range []string{box.Modules, box.Cache} {
			if err := os.MkdirAll(d, 0o755); err != nil {
				return err
			}
		}
		// コンテナの利用者（nobody）が書けるのは、ビルドのキャッシュだけにする。
		if err := os.Chmod(box.Cache, 0o777); err != nil {
			return err
		}
		dl := exec.CommandContext(ctx, "go", "mod", "download")
		dl.Dir = box.Src
		dl.Env = append(os.Environ(), "GOMODCACHE="+box.Modules, "GOFLAGS=-modcacherw", "GOTOOLCHAIN=local")
		if _, err := output(dl); err != nil {
			return err
		}
	}
	if needUI {
		m := nodeLine.FindStringSubmatch(read(filepath.Join(box.Src, "mise.toml")))
		if m == nil {
			return errors.New("mise.toml に Node.js のバージョン（1.2.3 の形）がありません")
		}
		box.NodeImage = "node:" + m[1] + "-slim"
		return box.InstallUI(ctx)
	}
	return nil
}
