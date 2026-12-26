// Package fake は port.Builder のフェイク実装。`go build` でビルドする計画を返す。
package fake

import (
	"fmt"
	"path"
	"path/filepath"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Builder は port.Builder のフェイク実装。target を、ソースコードのディレクトリからのパッケージのパス
// （例: cmd/kube-apiserver）として、`mise exec go@<バージョン> -- go build -gcflags=all=-N -l` でビルドする計画を返す。
// バイナリは <ソースコードのディレクトリ>/_kaidoku/bin/<target の最後の要素> にする。
type Builder struct{}

var _ port.Builder = Builder{}

// Plan は port.Builder を満たす。
func (Builder) Plan(src domain.BuildSource, target string) (domain.BuildPlan, error) {
	if !filepath.IsAbs(src.Dir) {
		return domain.BuildPlan{}, fmt.Errorf("fake builder: source directory %q: %w", src.Dir, domain.ErrInvalidPath)
	}
	if src.GoVersion == "" {
		return domain.BuildPlan{}, fmt.Errorf("fake builder: no Go version: %w", domain.ErrInvalidArgument)
	}
	overlay, err := src.OverlayFlag()
	if err != nil {
		return domain.BuildPlan{}, fmt.Errorf("fake builder: %w", err)
	}
	pkg, err := domain.CleanRepoPath(target)
	if err != nil {
		return domain.BuildPlan{}, fmt.Errorf("fake builder: target %q: %w", target, domain.ErrInvalidArgument)
	}
	binary := filepath.Join(src.Dir, "_kaidoku", "bin", path.Base(pkg))
	args := []string{"mise", "exec", "go@" + src.GoVersion, "--", "go", "build", "-gcflags=all=-N -l"}
	if overlay != "" {
		args = append(args, overlay)
	}
	return domain.BuildPlan{
		Source: src,
		Target: target,
		Command: domain.Command{
			Args: append(args, "-o", binary, "./"+pkg),
			Dir:  src.Dir,
		},
		Binary: binary,
	}, nil
}
