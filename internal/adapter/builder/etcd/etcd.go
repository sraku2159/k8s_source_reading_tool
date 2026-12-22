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
	"os"
	"path/filepath"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/sourcefacts"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は、この実装の登録の名前（domain.ComponentDefinition.Builder）。
const Name = "etcd"

// Target は、この実装がビルドできる対象。etcd のサーバ。
const Target = "server"

// outputDir は、バイナリとビルドのキャッシュを置く、src.Dir の下のディレクトリ。
const outputDir = "_kaidoku"

// shortSHALen は、GitSHA に使うコミットの先頭の文字数。etcd の scripts/build_lib.sh は
// `git rev-parse --short HEAD`（既定で7文字。重なりがあれば長くなる）を使う。ここでは Resolved の
// コミットだけで決まるように、常に先頭の7文字にする。
const shortSHALen = 7

// buildScript は、etcd のリポジトリの直下で動かすビルドのスクリプト。どのディレクトリでビルドするかと、version の表示に使う変数は、
// 定義（etcd.yaml）から選んで引数で渡す。`go build -C`（Go 1.20 から）ではなく cd で移るので、Go 1.16 を求める etcd 3.5.4 でも
// ビルドできる。
//
// 引数は、$1 がバイナリの絶対パス、$2 がサーバの main パッケージのディレクトリ、そのあとが go build に足す引数
// （-ldflags=-X=<変数>=<コミット> と -overlay=<パス>）。
const buildScript = `set -eu
out=$1
cd "$2"
shift 2
exec go build "-gcflags=all=-N -l" "$@" -o "$out" .
`

// unsupportedScript は、ビルドの方法がないソースのときに、ビルドの代わりに動かすスクリプト。理由（$1）をビルドのログに出して
// 終了コード 2 で終える。計画を誤りにせずビルドの失敗にするのは、理由をビルドのログで読めるようにするため。
const unsupportedScript = `printf '%s\n' "$1" >&2
exit 2
`

// scriptName は、sh -c に渡す $0（誤りの表示に出る名前）。
const scriptName = "kaidoku-etcd-build"

// Builder は port.Builder の実装。
//
// 計画のコマンドは次の形で、src.Dir で実行する。
//
//	mise exec go@<バージョン> -- sh -c <buildScript> kaidoku-etcd-build <Binary> <ディレクトリ> [-ldflags=-X=<GitSHA>=<コミットの先頭7文字>] [-overlay=<パス>]
//
// buildScript は、そのディレクトリで `go build -gcflags=all=-N -l [-ldflags=...] [-overlay=<パス>] -o <Binary> .` を動かす。
// どの形にも合わない etcd（3.3 以前）では、buildScript の代わりに、理由を出して終了コード 2 で終える unsupportedScript を動かす。
// 環境変数に CGO_ENABLED=0 と GOCACHE を足す。-ldflags に -s、-w は付けない（記号表とデバッグ情報を残す）。
// バイナリは <src.Dir>/_kaidoku/bin/etcd、ビルドのキャッシュ（GOCACHE）は <src.Dir>/_kaidoku/go-build にする。
//
// GOCACHE をソースの中に置くのは、Kubernetes のビルド（_output/local/go/cache）と同じに、バージョン（コミット）ごとに
// 分けるため。ソースのディレクトリを消せばそのバージョンのキャッシュも消え、ビルドのコンテナを作り直しても残る
// （docs/decisions/0036-dynamic-capabilities.md の「ディスク管理」）。GOMODCACHE は変えないので、取ってきた依存は
// これまでどおりバージョンをまたいで共有する。
//
// 注意: port.Builder はバイナリを src.Dir の中に置く決まりなので、etcd のリポジトリの作業ツリーに
// 未追跡のディレクトリ _kaidoku/ ができ、`git status` に出る（go は _ で始まるディレクトリを無視するので、
// ビルドの結果には影響しない）。.git/info/exclude に足す処理はこの実装では持たない。
type Builder struct {
	// Definition は、参照先のバージョンで変わる所の定義を返す。計画を立てるたびに呼ぶ。nil なら Builtin。
	Definition func() Definition
}

func (b Builder) definition() Definition {
	if b.Definition == nil {
		return Builtin()
	}
	return b.Definition()
}

var _ port.Builder = Builder{}

// Plan は port.Builder を満たす。target は Target だけを受け付ける。src.Dir のファイルを見て、etcd のリポジトリの形を定義から選ぶ。
func (b Builder) Plan(src domain.BuildSource, target string) (domain.BuildPlan, error) {
	if !filepath.IsAbs(src.Dir) {
		return domain.BuildPlan{}, fmt.Errorf("etcd builder: source directory %q: %w", src.Dir, domain.ErrInvalidPath)
	}
	if src.GoVersion == "" {
		return domain.BuildPlan{}, fmt.Errorf("etcd builder: no Go version: %w", domain.ErrInvalidArgument)
	}
	overlay, err := src.OverlayFlag()
	if err != nil {
		return domain.BuildPlan{}, fmt.Errorf("etcd builder: %w", err)
	}
	if target != Target {
		return domain.BuildPlan{}, fmt.Errorf("etcd builder: target %q (only %q can be built): %w", target, Target, domain.ErrInvalidArgument)
	}
	out := filepath.Join(src.Dir, outputDir)
	binary := filepath.Join(out, "bin", "etcd")
	def := b.definition()
	sel, err := sourcefacts.Select(def.Layouts, sourcefacts.Files(os.DirFS(src.Dir)))
	if err != nil {
		return domain.BuildPlan{}, fmt.Errorf("etcd builder: %w", err)
	}
	args := []string{"mise", "exec", "go@" + src.GoVersion, "--", "sh", "-c"}
	if sel.Chosen == nil {
		args = append(args, unsupportedScript, scriptName,
			fmt.Sprintf("etcd builder: %s in %s: etcd 3.3 and older (GOPATH layout) cannot be built yet", sourcefacts.Reason(sel), src.Dir))
	} else {
		args = append(args, buildScript, scriptName, binary)
		args = append(args, sel.Chosen.Value.buildArgs(src.Resolved.Commit, overlay)...)
	}
	return domain.BuildPlan{
		Source: src,
		Target: target,
		Command: domain.Command{
			Args: args,
			Env:  []string{"CGO_ENABLED=0", "GOCACHE=" + filepath.Join(out, "go-build")},
			Dir:  src.Dir,
		},
		Binary: binary,
	}, nil
}

// buildArgs は、buildScript の2つ目からの引数を返す。commit と overlay（-overlay=<パス>）は、空なら渡さない。
func (l Layout) buildArgs(commit, overlay string) []string {
	args := []string{"./" + l.Dir}
	if sha := commit[:min(len(commit), shortSHALen)]; sha != "" {
		args = append(args, "-ldflags=-X="+l.GitSHAVariable+"="+sha)
	}
	if overlay != "" {
		args = append(args, overlay)
	}
	return args
}
