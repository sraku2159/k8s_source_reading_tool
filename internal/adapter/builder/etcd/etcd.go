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

// Target は、この実装がビルドできる対象。etcd のサーバ。
const Target = "server"

// outputDir は、バイナリとビルドのキャッシュを置く、src.Dir の下のディレクトリ。
const outputDir = "_kaidoku"

// shortSHALen は、GitSHA に使うコミットの先頭の文字数。etcd の scripts/build_lib.sh は
// `git rev-parse --short HEAD`（既定で7文字。重なりがあれば長くなる）を使う。ここでは Resolved の
// コミットだけで決まるように、常に先頭の7文字にする。
const shortSHALen = 7

// buildScript は、etcd のリポジトリの直下で動かすビルドのスクリプト。サーバのパッケージの場所と、version の表示に
// 使う変数（scripts/build_lib.sh が -X で設定するもの）は etcd のバージョンで違うので、ファイルがあるかで分ける
// （docs/decisions/0035-version-differences.md。計画はファイルを読まずに作るので、分けるのは実行するとき）。
// 新しい形を足すときは、ここに分岐を1つ足す。
//
//   - server/go.mod がある（etcd 3.5 から）: server/ のモジュール。変数は go.etcd.io/etcd/api/v3/version.GitSHA。
//     `go build -C`（Go 1.20 から）ではなく cd で移るので、Go 1.16 を求める etcd 3.5.4 でもビルドできる。
//   - go.mod だけがある（etcd 3.4）: リポジトリの直下の main。変数は go.etcd.io/etcd/version.GitSHA。
//   - どちらもない（etcd 3.3 以前。GOPATH の形）: まだビルドできない。理由を出して終了コード 2 で終える。
//
// 引数は、$1 がバイナリの絶対パス、$2 がコミットの先頭（空なら -ldflags を付けない）、そのあとが go build に足す
// 引数（-overlay=<パス>）。
const buildScript = `set -eu
out=$1
sha=$2
shift 2
if [ -f server/go.mod ]; then
	cd server
	ver=go.etcd.io/etcd/api/v3/version
elif [ -f go.mod ]; then
	ver=go.etcd.io/etcd/version
else
	echo "etcd builder: no server/go.mod or go.mod in $(pwd): etcd 3.3 and older (GOPATH layout) cannot be built yet" >&2
	exit 2
fi
if [ -n "$sha" ]; then
	set -- "-ldflags=-X=$ver.GitSHA=$sha" "$@"
fi
exec go build "-gcflags=all=-N -l" "$@" -o "$out" .
`

// scriptName は、sh -c に渡す $0（誤りの表示に出る名前）。
const scriptName = "kaidoku-etcd-build"

// Builder は port.Builder の実装。
//
// 計画のコマンドは次の形で、src.Dir で実行する。
//
//	mise exec go@<バージョン> -- sh -c <buildScript> kaidoku-etcd-build <Binary> <コミットの先頭7文字> [-overlay=<パス>]
//
// buildScript は、etcd のバージョンに合わせて `go build -gcflags=all=-N -l [-ldflags=-X=<GitSHA>=<コミット>] [-overlay=<パス>] -o <Binary> .`
// を動かす。環境変数に CGO_ENABLED=0 と GOCACHE を足す。-ldflags に -s、-w は付けない（記号表とデバッグ情報を残す）。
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
	overlay, err := src.OverlayFlag()
	if err != nil {
		return domain.BuildPlan{}, fmt.Errorf("etcd builder: %w", err)
	}
	if target != Target {
		return domain.BuildPlan{}, fmt.Errorf("etcd builder: target %q (only %q can be built): %w", target, Target, domain.ErrInvalidArgument)
	}
	out := filepath.Join(src.Dir, outputDir)
	binary := filepath.Join(out, "bin", "etcd")
	c := src.Resolved.Commit
	c = c[:min(len(c), shortSHALen)]
	args := []string{
		"mise", "exec", "go@" + src.GoVersion, "--",
		"sh", "-c", buildScript, scriptName, binary, c,
	}
	if overlay != "" {
		args = append(args, overlay)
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
