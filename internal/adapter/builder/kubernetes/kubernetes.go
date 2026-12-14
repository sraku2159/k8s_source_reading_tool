// Package kubernetes は port.Builder の実装。Kubernetes のリポジトリの `make` でコンポーネントをビルドする計画を返す。
package kubernetes

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録の名前。domain.ComponentDefinition.Builder にこの名前を書くと、この実装を使う。
const Name = "kubernetes"

// Builder は port.Builder の実装。target を `cmd/<名前>`（例: cmd/kube-apiserver）として、
// `mise exec go@<版> -- make WHAT=<target> DBG=1` でビルドする計画を返す。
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

// Plan は port.Builder を満たす。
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
	var env []string
	if overlay != "" {
		// make は GOFLAGS を go のコマンドに渡す（build/root/Makefile の「GOFLAGS: Extra flags to pass to 'go' when building.」）。
		// 呼ぶ側の環境の GOFLAGS は、この値で置き換わる。
		env = []string{"GOFLAGS=" + overlay}
	}
	return domain.BuildPlan{
		Source: src,
		Target: target,
		Command: domain.Command{
			Args: []string{"mise", "exec", "go@" + src.GoVersion, "--", "make", "WHAT=" + target, "DBG=1"},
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
