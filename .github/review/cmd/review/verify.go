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

var goLine = regexp.MustCompile(`(?m)^go (\d+\.\d+\.\d+)$`)

// verify は、候補に付いたテストを隔離したコンテナで動かし、結果を入れたレビューをジョブの出力 review に書く。
func verify(ctx context.Context, repo, work, packed string) error {
	r, err := record.Unpack(packed)
	if err != nil {
		return err
	}
	src, modules, cache := filepath.Join(work, "src"), filepath.Join(work, "mod"), filepath.Join(work, "cache")
	if err := export(ctx, repo, src); err != nil {
		return err
	}
	m := goLine.FindStringSubmatch(read(filepath.Join(src, "go.mod")))
	if m == nil {
		return errors.New("go.mod に Go のバージョン（1.2.3 の形）がありません")
	}
	for _, d := range []string{modules, cache} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	// コンテナの利用者（nobody）が書けるのは、ビルドのキャッシュだけにする。
	if err := os.Chmod(cache, 0o777); err != nil {
		return err
	}
	// コンテナにはネットワークがないので、モジュールは先に取っておく。ここでは PR のコードは動かない。
	dl := exec.CommandContext(ctx, "go", "mod", "download")
	dl.Dir = src
	dl.Env = append(os.Environ(), "GOMODCACHE="+modules, "GOFLAGS=-modcacherw", "GOTOOLCHAIN=local")
	if _, err := output(dl); err != nil {
		return err
	}
	box := sandbox.Runner{Src: src, Modules: modules, Cache: cache, Image: "golang:" + m[1]}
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
