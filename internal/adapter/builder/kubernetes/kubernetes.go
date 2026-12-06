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
	return domain.BuildPlan{
		Source: src,
		Target: target,
		Command: domain.Command{
			Args: []string{"mise", "exec", "go@" + src.GoVersion, "--", "make", "WHAT=" + target, "DBG=1"},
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
