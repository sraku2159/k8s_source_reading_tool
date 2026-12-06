// Package etcd は port.Builder の実装。etcd をデバッガで追える形でビルドする計画を返す。
//
// ビルドの仕方は docs/experiments/0008-etcd-debug-build.md の案B（etcd のリポジトリの server/ で
// `go build -gcflags=all=-N -l` を直接呼ぶ）に従う。etcd の scripts/build.sh は、GO_BUILD_FLAGS を引用符なしで
// 展開するので、`-gcflags=all=-N -l` を渡せない。
//
// `-trimpath` は付けないので、バイナリのデバッグ情報にはビルドしたマシンのソースの絶対パスが入り、
// Delve の substitute-path は要らない。ただし、これは Delve とソースを表示する側が、ビルドした
// マシンの同じパスのファイルを読める場合に限る。別のパスで読む構成にするときは、substitute-path の
// 規則を計画か定義に持たせる必要がある。
package etcd

import (
	"fmt"
	"path/filepath"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は、この実装の登録の名前（domain.ComponentDefinition.Builder）。
const Name = "etcd"

// Target は、この実装がビルドできる対象。etcd のリポジトリの中の、etcd のサーバのモジュールのディレクトリ。
const Target = "server"

// gitSHAVariable は、etcd が version の表示に使う変数（scripts/build_lib.sh が -X で設定するもの）。
const gitSHAVariable = "go.etcd.io/etcd/api/v3/version.GitSHA"

// Builder は port.Builder の実装。
//
// 計画のコマンドは次の形で、src.Dir で実行する。
//
//	mise exec go@<版> -- go build -C server -gcflags=all=-N -l -ldflags=-X=<GitSHA>=<コミット> -o <Binary> .
//
// 環境変数に CGO_ENABLED=0 を足す。-ldflags に -s、-w は付けない（記号表とデバッグ情報を残す）。
// バイナリは <src.Dir>/_kaidoku/bin/etcd にする。
type Builder struct{}

var _ port.Builder = Builder{}

// Plan は port.Builder を満たす。target は Target だけを受け付ける。
func (Builder) Plan(src domain.BuildSource, target string) (domain.BuildPlan, error) {
	if !filepath.IsAbs(src.Dir) {
		return domain.BuildPlan{}, fmt.Errorf("etcd builder: source directory %q: %w", src.Dir, domain.ErrInvalidPath)
	}
	if src.GoVersion == "" {
		return domain.BuildPlan{}, fmt.Errorf("etcd builder: no Go version: %w", domain.ErrInvalidArgument)
	}
	if target != Target {
		return domain.BuildPlan{}, fmt.Errorf("etcd builder: target %q (only %q can be built): %w", target, Target, domain.ErrInvalidArgument)
	}
	binary := filepath.Join(src.Dir, "_kaidoku", "bin", "etcd")
	args := []string{
		"mise", "exec", "go@" + src.GoVersion, "--",
		"go", "build", "-C", Target,
		"-gcflags=all=-N -l",
	}
	if c := src.Resolved.Commit; c != "" {
		args = append(args, "-ldflags=-X="+gitSHAVariable+"="+c)
	}
	args = append(args, "-o", binary, ".")
	return domain.BuildPlan{
		Source: src,
		Target: target,
		Command: domain.Command{
			Args: args,
			Env:  []string{"CGO_ENABLED=0"},
			Dir:  src.Dir,
		},
		Binary: binary,
	}, nil
}
