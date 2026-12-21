// Package kubernetes は port.Builder の実装。Kubernetes のリポジトリの `make` でコンポーネントをビルドする計画を返す。
package kubernetes

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録の名前。domain.ComponentDefinition.Builder にこの名前を書くと、この実装を使う。
const Name = "kubernetes"

// Builder は port.Builder の実装。target を `cmd/<名前>`（例: cmd/kube-apiserver）として、
// `mise exec go@<バージョン> -- make WHAT=<target> DBG=1` でビルドする計画を返す。v1.24 以前は DBG=1 の代わりか追加の変数を渡す
// （debugVariants）。
//
// DBG=1 は、最適化とインライン化を無効にし（-gcflags=all=-N -l）、記号表とデバッグ情報を残す
// （https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/lib/golang.sh?plain=1#L941）。
//
// バイナリは <ソースコードのディレクトリ>/_output/bin/<名前> にする。make はバイナリを
// _output/local/bin/<os>/<arch>/ に置き、ビルドしたマシンの os と arch の側を指す _output/bin のシンボリックリンクを
// 作る（https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/lib/golang.sh?plain=1#L670-L673）。
// 計画を実行するマシンとコンポーネントを起動するマシンは同じなので、os と arch を含まない側のパスを使う。
// 場所が make の出力と一致することは、build tag `k8sbuild` のテストで v1.36.0 と v1.37.0 を使って確かめる。
//
// 前提と、確かめた制約（`internal/adapter/builder/kubernetes/acceptance_k8sbuild_test.go` を参照）:
//
//   - _output/bin はビルドのたびに `rm -f` して `ln -s` で作り直される
//     （https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/lib/golang.sh?plain=1#L672-L673）。
//     リンク先は、make を実行したマシンの os と arch の _output/local/bin/<os>/<arch>（クロスコンパイルはしない）。
//     そのため、ビルドのあいだは Binary を起動しない前提にする（リンクが一瞬ない）。
//   - 環境変数 KUBE_OUTPUT_SUBPATH が設定されている（空でも）と、make は _output/bin を作らない
//     （https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/lib/golang.sh?plain=1#L669 は `${KUBE_OUTPUT_SUBPATH+x}` で
//     「設定されているか」を見る）。Command.Env では値を足せるが外せないので、`KUBE_OUTPUT_SUBPATH=` を足しても直らない。
//     そのため、計画を実行する側が KUBE_OUTPUT_SUBPATH を設定しない前提にする。
//   - 実行中のバイナリはビルドで更新されない。make は go install のあと、_output/local/bin/<os>/<arch> の
//     同名のバイナリに `cp -p` で上書きする
//     （https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/lib/golang.sh?plain=1#L679-L682）。コピー先が
//     実行中だと ETXTBSY で失敗し、make は終了コード 0 のまま、Binary は古いままになる。v1.36.0 で、実行中の
//     kube-apiserver があるときに計画のコマンドを再実行して確かめた（出力に "cp: cannot create regular file
//     ...: Text file busy"、終了コード 0、mtime とハッシュは変わらない）。Binary を先に消すと、実行中のプロセスは
//     そのまま動き、新しいバイナリが置かれる（同じ実験で確かめた）。動かし続けたままのビルドし直し
//     （port.BuildRunner）は、この制約を含めて ComponentSupervisor の実装（#28）と決める。Plan は、
//     同じ入力に同じ計画を返す契約があり、ここでは対処を入れない。
type Builder struct{}

var _ port.Builder = Builder{}

// buildScript は、make が go build のフラグを組み立てるスクリプト（参照先の直下からの相対パス）。
const buildScript = "hack/lib/golang.sh"

// debugVariant は、デバッグ用のビルドの make の変数と、それを使う buildScript の見分け方。
type debugVariant struct {
	// marker は、この変数で組み立てる buildScript にだけある文字列。
	marker string
	// vars は、make に渡す変数。
	vars []string
}

// debugVariants は、デバッグ用のビルドの変数を、見分ける順に並べた表。Kubernetes のバージョンの番号ではなく、buildScript の中身で
// 選ぶ（docs/decisions/0035-version-differences.md）。どの変数でも、最適化とインライン化を無効にし、記号表とデバッグ情報を残し、
// デバッグ情報のソースのパスを絶対パスにする（追跡の実装が、絶対パスを前提にリポジトリのパスへ直す。internal/adapter/internal/sourcepath）。
var debugVariants = []debugVariant{
	// v1.24: DBG=1 でも -trimpath=<ソースコードのディレクトリ> が付く。その後ろに入る GOGCFLAGS で打ち消す
	// （https://github.com/kubernetes/kubernetes/blob/v1.24.0/hack/lib/golang.sh?plain=1#L805-L808）。
	{marker: `gogcflags="${gogcflags} -N -l"`, vars: []string{"DBG=1", "GOGCFLAGS=-trimpath="}},
	// v1.25 以降。GOGCFLAGS も渡すと、後ろに足される「all=-N -l」がコンパイラの引数になって失敗する
	// （https://github.com/kubernetes/kubernetes/blob/v1.25.0/hack/lib/golang.sh?plain=1#L840-L843）。
	{marker: "${DBG:-}", vars: []string{"DBG=1"}},
	// v1.15 から v1.23: DBG がなく、GOLDFLAGS を渡さないと -s -w が付く。GOGCFLAGS の後ろには
	// -trimpath=<ソースコードのディレクトリ> が必ず付くので、末尾の -D の値として読ませて無効にする。-D は相対パスの import
	// （"./x"）を解決するときの基準で、Kubernetes は相対パスの import を使わないので、ビルドの結果は変わらない
	// （https://github.com/kubernetes/kubernetes/blob/v1.23.0/hack/lib/golang.sh?plain=1#L805-L807）。
	{marker: "${GOLDFLAGS=-s -w", vars: []string{"GOLDFLAGS=", "GOGCFLAGS=all=-N -l -D"}},
}

// gopathMarker は、make が _output/local/go/src/k8s.io/kubernetes（参照先の直下へのシンボリックリンク）に移ってビルドする
// buildScript（v1.29 以前）にだけある文字列
// （https://github.com/kubernetes/kubernetes/blob/v1.29.0/hack/lib/golang.sh?plain=1#L451）。
const gopathMarker = `local go_pkg_dir="${KUBE_GOPATH}/src/`

// debugVars は、buildScript の中身 script に合うデバッグ用のビルドの変数を返す。表にない書き方なら false を返す。
func debugVars(script string) ([]string, bool) {
	for _, v := range debugVariants {
		if strings.Contains(script, v.marker) {
			return slices.Clone(v.vars), true
		}
	}
	return nil, false
}

// Plan は port.Builder を満たす。src.Dir の buildScript を読んで、デバッグ用のビルドの変数を選ぶ。v1.29 以前（gopathMarker）では、
// 書き換えたソース（src.Edit）のビルドを誤りにする。
func (Builder) Plan(src domain.BuildSource, target string) (domain.BuildPlan, error) {
	if !filepath.IsAbs(src.Dir) {
		return domain.BuildPlan{}, fmt.Errorf("kubernetes builder: source directory %q: %w", src.Dir, domain.ErrInvalidPath)
	}
	if src.GoVersion == "" {
		return domain.BuildPlan{}, fmt.Errorf("kubernetes builder: no Go version: %w", domain.ErrInvalidArgument)
	}
	name, err := commandName(target)
	if err != nil {
		return domain.BuildPlan{}, err
	}
	overlay, err := src.OverlayFlag()
	if err != nil {
		return domain.BuildPlan{}, fmt.Errorf("kubernetes builder: %w", err)
	}
	script, err := os.ReadFile(filepath.Join(src.Dir, filepath.FromSlash(buildScript)))
	if err != nil {
		return domain.BuildPlan{}, fmt.Errorf("kubernetes builder: %w", err)
	}
	vars, ok := debugVars(string(script))
	if !ok {
		return domain.BuildPlan{}, fmt.Errorf("kubernetes builder: %s has no known way to keep debug information (Kubernetes v1.15 or later is supported): %w", buildScript, domain.ErrInvalidArgument)
	}
	var env []string
	if overlay != "" {
		// overlay のファイルは src.Dir の下のパスで書かれているので、別のパスでビルドする make では置き換わらず、書き換える前の
		// ソースのままビルドが成功する。気づけないので、ビルドを始める前に誤りにする。
		if strings.Contains(string(script), gopathMarker) {
			return domain.BuildPlan{}, fmt.Errorf("kubernetes builder: edited sources cannot be built with this version yet (make builds in _output/local/go/src, Kubernetes v1.29 or earlier); build without the edit: %w", domain.ErrInvalidArgument)
		}
		// make は GOFLAGS を go のコマンドに渡す（build/root/Makefile の「GOFLAGS: Extra flags to pass to 'go' when building.」）。
		// 呼ぶ側の環境の GOFLAGS は、この値で置き換わる。
		env = []string{"GOFLAGS=" + overlay}
	}
	return domain.BuildPlan{
		Source: src,
		Target: target,
		Command: domain.Command{
			Args: append([]string{"mise", "exec", "go@" + src.GoVersion, "--", "make", "WHAT=" + target}, vars...),
			Env:  env,
			Dir:  src.Dir,
		},
		Binary: filepath.Join(src.Dir, "_output", "bin", name),
	}, nil
}

// commandName は、target が `cmd/<名前>` の形かを確かめて、名前を返す。
func commandName(target string) (string, error) {
	clean, err := domain.CleanRepoPath(target)
	if err != nil || clean != target {
		return "", fmt.Errorf("kubernetes builder: target %q is not in the form cmd/<name>: %w", target, domain.ErrInvalidArgument)
	}
	dir, name := path.Split(target)
	if dir != "cmd/" || name == "" || strings.ContainsAny(name, " \t\n=") {
		return "", fmt.Errorf("kubernetes builder: target %q is not in the form cmd/<name>: %w", target, domain.ErrInvalidArgument)
	}
	return name, nil
}
