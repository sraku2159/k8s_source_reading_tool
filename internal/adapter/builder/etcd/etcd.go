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
	"path"
	"path/filepath"
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/internal/goroot"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/misego"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/sourcefacts"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は、この実装の登録の名前（domain.ComponentDefinition.Builder）。
const Name = "etcd"

// Target は、この実装がビルドできる対象。etcd のサーバ。
const Target = "server"

// OutputDir は、バイナリとビルドのキャッシュを置く、src.Dir の下のディレクトリ。
const OutputDir = "_kaidoku"

// shortSHALen は、GitSHA に使うコミットの先頭の文字数。etcd の scripts/build_lib.sh は
// `git rev-parse --short HEAD`（デフォルトで7文字。重なりがあれば長くなる）を使う。ここでは Resolved の
// コミットだけで決まるように、常に先頭の7文字にする。
const shortSHALen = 7

// buildScript は、etcd のリポジトリの直下で動かすビルドのスクリプト。どのディレクトリでビルドするかと、version の表示に使う変数は、
// 定義（etcd.yaml）から選んで引数で渡す。`go build -C`（Go 1.20 から）ではなく cd で移るので、Go 1.16 を求める etcd 3.5.4 でも
// ビルドできる。
//
// 引数は、$1 がバイナリの絶対パス、$2 がサーバの main パッケージのディレクトリ、$3 が go.mod のコピーの絶対パス（コピーしないなら空）、
// そのあとが go build に足す引数（-mod=vendor、-ldflags=-X=<変数>=<コミット>、-overlay=<パス>）。$3 があれば、go.mod と go.sum を
// コピーし、go がソースの go.sum でなくコピーに書き足すようにする（-modfile。go.sum のコピーは拡張子を .sum に変えた名前になる）。
const buildScript = `set -eu
out=$1
dir=$2
modfile=$3
shift 3
cd "$dir"
if [ -n "$modfile" ]; then
  mkdir -p "$(dirname "$modfile")"
  cp go.mod "$modfile"
  cp go.sum "${modfile%.mod}.sum"
  set -- -mod=mod "-modfile=$modfile" "$@"
fi
exec go build "-gcflags=all=-N -l" "$@" -o "$out" .
`

// gopathScript は、go.mod がないソース（ModulesGopath）で、buildScript の代わりに動かすスクリプト。
//
// 引数は、$1 が GOPATH（絶対パス）、$2 がその src からのシンボリックリンクの先、そのあとが動かすコマンド。リンクはこのツールのディレクトリに
// 作り、ソースには何も書かない。
const gopathScript = `set -eu
gopath=$1
target=$2
shift 2
mkdir -p "$gopath"
rm -f "$gopath/src"
ln -s "$target" "$gopath/src"
exec "$@"
`

// unsupportedScript は、ビルドの方法がないソースのときに、ビルドの代わりに動かすスクリプト。理由（$1）をビルドのログに出して
// 終了コード 2 で終える。計画をエラーにせずビルドの失敗にするのは、理由をビルドのログで読めるようにするため。
const unsupportedScript = `printf '%s\n' "$1" >&2
exit 2
`

// scriptName は、sh -c に渡す $0（エラーの表示に出る名前）。
const scriptName = "kaidoku-etcd-build"

// Builder は port.Builder の実装。
//
// 計画のコマンドは次の形で、src.Dir で実行する（Go 1.8 以前では、mise exec に GOROOT も渡す。misego.Exec）。
//
//	mise exec go@<バージョン> -- sh -c <buildScript> kaidoku-etcd-build <Binary> <ディレクトリ> <go.mod のコピーか空> [-mod=vendor] [-ldflags=-X=<GitSHA>=<コミットの先頭7文字>] [-overlay=<パス>]
//
// buildScript は、そのディレクトリで `go build -gcflags=all=-N -l [-mod=...] [-modfile=...] [-ldflags=...] [-overlay=<パス>] -o <Binary> .`
// を動かす。依存の読み方（-mod と -modfile）は、定義の Layout.Modules とビルドに使う Go で決める（Layout.moduleArgs）。
// go.mod がない etcd（3.0 から 3.3）では、gopathScript が GOPATH を組み立て、そこで go build を動かす（Layout.gopathCommand）。
// どの形にも合わない etcd（2 以前）では、buildScript の代わりに、理由を出して終了コード 2 で終える unsupportedScript を動かす。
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
	if overlay != "" && domain.CompareGoVersions(src.GoVersion, overlayGo) < 0 {
		return domain.BuildPlan{}, fmt.Errorf("etcd builder: edited sources cannot be built with Go %s (go build takes -overlay from Go %s); build without the edit: %w", src.GoVersion, overlayGo, domain.ErrInvalidArgument)
	}
	if target != Target {
		return domain.BuildPlan{}, fmt.Errorf("etcd builder: target %q (only %q can be built): %w", target, Target, domain.ErrInvalidArgument)
	}
	out := filepath.Join(src.Dir, OutputDir)
	binary := filepath.Join(out, "bin", "etcd")
	def := b.definition()
	sel, err := sourcefacts.Select(def.Layouts, sourcefacts.Files(os.DirFS(src.Dir)))
	if err != nil {
		return domain.BuildPlan{}, fmt.Errorf("etcd builder: %w", err)
	}
	run := []string{"sh", "-c", unsupportedScript, scriptName,
		fmt.Sprintf("etcd builder: %s in %s: etcd 2 and older cannot be built yet", sourcefacts.Reason(sel), src.Dir)}
	env := []string{"CGO_ENABLED=0", "GOCACHE=" + filepath.Join(out, "go-build")}
	if sel.Chosen != nil {
		layout := sel.Chosen.Value
		flags := layout.buildFlags(src.Resolved.Commit, overlay)
		if layout.Modules == ModulesGopath {
			gopath := filepath.Join(out, "gopath")
			run = layout.gopathCommand(src.GoVersion, out, gopath, binary, flags)
			env = append(env, "GO111MODULE=off", "GOPATH="+gopath)
		} else {
			run = layout.moduleCommand(src.GoVersion, out, binary, flags)
		}
	}
	return domain.BuildPlan{
		Source: src,
		Target: target,
		Command: domain.Command{
			Args: misego.Exec(src.GoVersion, run...),
			Env:  env,
			Dir:  src.Dir,
		},
		Binary: binary,
	}, nil
}

// moduleCommand は、go.mod のあるソースをビルドするコマンドを返す。out は OutputDir の絶対パス、flags は go build に足す引数。
func (l Layout) moduleCommand(goVersion, out, binary string, flags []string) []string {
	modfile, moduleFlags := l.moduleArgs(goVersion, filepath.Join(out, "build.mod"))
	return slices.Concat([]string{"sh", "-c", buildScript, scriptName, binary, "./" + l.Dir, modfile}, moduleFlags, flags)
}

// patternFlagsGo は、-gcflags に対象のパッケージ（all=）を書け、標準ライブラリを GOROOT でなくビルドのキャッシュに書くようになった
// Go のバージョン（https://go.dev/doc/go1.10#build）。
const patternFlagsGo = "1.10"

// gopathCommand は、go.mod のないソースを、gopath を GOPATH にしてビルドするコマンドを返す。out は OutputDir の絶対パス、flags は
// go build に足す引数。Go 1.9 以前では、標準ライブラリを専用の GOROOT に用意してからビルドする（goroot.Command）。
func (l Layout) gopathCommand(goVersion, out, gopath, binary string, flags []string) []string {
	src := path.Join("..", "..", l.GopathSrc) // _kaidoku/gopath から見た、参照先の中のディレクトリ。
	build := func(gcflags ...string) []string {
		return slices.Concat([]string{"sh", "-c", gopathScript, scriptName, gopath, src, "go", "build"}, gcflags,
			flags, []string{"-o", binary, path.Join(l.ImportPath, l.Dir)})
	}
	if domain.CompareGoVersions(goVersion, patternFlagsGo) < 0 {
		return goroot.Command(filepath.Join(out, "goroot"), "", build("-gcflags=-N -l")...)
	}
	// Go 1.10 の runtime を -N -l でビルドすると、arm64 では起動してすぐ落ちる（newstack at runtime.(*timespec).set_sec）。
	// runtime だけはふつうの引数でビルドする。
	return build("-gcflags=all=-N -l", "-gcflags=runtime=")
}

// overlayGo は、go build が -overlay を受け取るようになった Go のバージョン（https://go.dev/doc/go1.16#overlay-flag）。
const overlayGo = "1.16"

// modfileGo は、go build が -modfile を受け取り、vendor/ を go.mod と突き合わせるようになった Go のバージョン
// （https://go.dev/doc/go1.14#go-flags 、https://go.dev/doc/go1.14#vendor）。
const modfileGo = "1.14"

// moduleArgs は、依存の読み方を、go.mod のコピーの場所（コピーしないなら空）と、go build に足す引数で返す。copied はコピーを置くパス。
func (l Layout) moduleArgs(goVersion, copied string) (modfile string, flags []string) {
	switch {
	case l.Modules == ModulesDefault:
		return "", nil
	case domain.CompareGoVersions(goVersion, modfileGo) < 0:
		// Go 1.13 までは vendor/ を go.mod と突き合わせないので、上流が入れた依存をそのまま使える。
		return "", []string{"-mod=vendor"}
	case l.Modules == ModulesUnlistedVendor:
		return copied, nil
	default:
		return "", nil
	}
}

// buildFlags は、go build に足す、version の表示に使うコミットと、書き換えの引数を返す。commit と overlay（-overlay=<パス>）は、
// 空なら渡さない。
func (l Layout) buildFlags(commit, overlay string) []string {
	var args []string
	if sha := commit[:min(len(commit), shortSHALen)]; sha != "" {
		args = append(args, "-ldflags=-X="+l.GitSHAVariable+"="+sha)
	}
	if overlay != "" {
		args = append(args, overlay)
	}
	return args
}
