package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/flagdocsource/help"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// 設定値の説明: 参照先からビルドしたバイナリの --help を解析する。バイナリの場所は、コンポーネントの定義と
// ビルドの方法から作るビルドの計画（domain.BuildPlan.Binary）で決める。
func init() {
	flagDocSources.Register("help", func(env Env) (port.FlagDocSource, error) {
		planner, err := newBuildPlanner(env)
		if err != nil {
			return nil, err
		}
		return help.New(planner)
	})
}

// buildPlanner は、usecase.Cluster がビルドに使うのと同じ計画を作る。ソースのディレクトリは、作業ツリーなら
// その作業ツリー、それ以外は usecase.Cluster が取り出す <WorkDir>/source/<ソースの名前>/<コミット>
// （usecase の Cluster.sourceDir と同じ決まり）。
type buildPlanner struct {
	catalog  port.ComponentCatalog
	builders map[string]port.Builder
	workDir  string
}

// newBuildPlanner は、env で選んだコンポーネントの定義とビルドの方法から計画を作る buildPlanner を返す。
func newBuildPlanner(env Env) (buildPlanner, error) {
	catalog, err := componentCatalogs.Select(env, env.Use)
	if err != nil {
		return buildPlanner{}, err
	}
	builderSet, err := builders.All(env)
	if err != nil {
		return buildPlanner{}, err
	}
	return buildPlanner{catalog: catalog, builders: builderSet, workDir: env.WorkDir}, nil
}

// Plan は help.Planner を満たす。
func (p buildPlanner) Plan(ctx context.Context, component domain.ComponentName, src domain.ResolvedSource) (domain.BuildPlan, error) {
	def, err := p.catalog.Get(ctx, component)
	if err != nil {
		return domain.BuildPlan{}, err
	}
	b, ok := p.builders[def.Builder]
	if !ok {
		return domain.BuildPlan{}, fmt.Errorf("builder %q: %w", def.Builder, domain.ErrNotFound)
	}
	var dir string
	if src.WorkTree != "" {
		if !filepath.IsAbs(src.WorkTree) {
			return domain.BuildPlan{}, fmt.Errorf("working tree %q is not an absolute path: %w", src.WorkTree, domain.ErrInvalidPath)
		}
		dir = filepath.Clean(src.WorkTree)
	} else {
		for _, part := range []string{string(def.Source), src.Commit} {
			if part == "" || part == "." || part == ".." || strings.ContainsAny(part, `/\`) || strings.ContainsRune(part, 0) {
				return domain.BuildPlan{}, fmt.Errorf("source %q at commit %q cannot be a directory name: %w", def.Source, src.Commit, domain.ErrInvalidArgument)
			}
		}
		dir = filepath.Join(p.workDir, "source", string(def.Source), src.Commit)
	}
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return domain.BuildPlan{}, fmt.Errorf("source of %s is not fetched yet (%s): %w", component, dir, domain.ErrNotReady)
	}
	goVersion, err := domain.ReadGoVersion(func(name string) ([]byte, error) {
		return os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	})
	if err != nil {
		return domain.BuildPlan{}, err
	}
	return b.Plan(domain.BuildSource{Resolved: src, Dir: dir, GoVersion: goVersion}, def.BuildTarget)
}
