package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/factsource/source"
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
		environ, err := newLaunchEnviron(env)
		if err != nil {
			return nil, err
		}
		return help.New(planner, environ)
	})
}

// buildPlanner は、usecase.Cluster がビルドに使うのと同じ計画を作る。ソースのディレクトリは、作業ツリーなら
// その作業ツリー、それ以外は usecase.Cluster が取り出す <WorkDir>/source/<ソースの名前>/<コミット>
// （usecase の Cluster.sourceDir と同じ決まり）。
type buildPlanner struct {
	catalog  port.ComponentCatalog
	builders map[string]port.Builder
	// goVersions は、参照先のビルドに使う Go のバージョンの決め方。
	goVersions func() domain.GoVersionRules
	workDir    string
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
	goVersions, err := definitions.CurrentWhole(goVersionDefinition, env.Definitions)
	if err != nil {
		return buildPlanner{}, err
	}
	return buildPlanner{catalog: catalog, builders: builderSet, goVersions: goVersions, workDir: env.WorkDir}, nil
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
	dir, err := p.sourceDir(def.Source, src)
	if err != nil {
		return domain.BuildPlan{}, fmt.Errorf("source of %s: %w", component, err)
	}
	goChoice, err := p.goVersions().Read(func(name string) ([]byte, error) {
		return os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	})
	if err != nil {
		return domain.BuildPlan{}, err
	}
	target, err := buildTarget(def, dir)
	if err != nil {
		return domain.BuildPlan{}, err
	}
	return b.Plan(domain.BuildSource{Resolved: src, Dir: dir, GoVersion: goChoice.Version}, target)
}

// buildTarget は、def のビルドの対象を、dir に取り出したソースから選ぶ。決まりは usecase.Cluster と同じ
// （domain.ChooseBuildTarget）。
func buildTarget(def domain.ComponentDefinition, dir string) (string, error) {
	keys := domain.BuildTargetFactKeys(def)
	if len(keys) == 0 {
		return def.BuildTarget, nil
	}
	facts, err := source.FileFacts(dir, keys)
	if err != nil {
		return "", fmt.Errorf("build target of %s: %w", def.Name, err)
	}
	return domain.ChooseBuildTarget(def, facts)
}

// sourceDir は、参照先 src のソースのディレクトリを返す。定義のソースの名前 name は、動いているクラスタをビルドした
// あとに変わりうる（外の定義の読み直し）。name の下になければ、同じコミットを取り出したほかのソースのディレクトリを使う
// （コミットが同じなら中身は同じ）。どこにもなければ domain.ErrNotReady を返す。
func (p buildPlanner) sourceDir(name domain.SourceName, src domain.ResolvedSource) (string, error) {
	if src.WorkTree != "" {
		if !filepath.IsAbs(src.WorkTree) {
			return "", fmt.Errorf("working tree %q is not an absolute path: %w", src.WorkTree, domain.ErrInvalidPath)
		}
		return existingDir(filepath.Clean(src.WorkTree))
	}
	for _, part := range []string{string(name), src.Commit} {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, `/\`) || strings.ContainsRune(part, 0) {
			return "", fmt.Errorf("source %q at commit %q cannot be a directory name: %w", name, src.Commit, domain.ErrInvalidArgument)
		}
	}
	root := filepath.Join(p.workDir, "source")
	dir, err := existingDir(filepath.Join(root, string(name), src.Commit))
	if !errors.Is(err, domain.ErrNotReady) {
		return dir, err
	}
	names, readErr := os.ReadDir(root)
	if readErr != nil && !errors.Is(readErr, fs.ErrNotExist) {
		return "", readErr
	}
	for _, n := range names {
		if other, err := existingDir(filepath.Join(root, n.Name(), src.Commit)); err == nil {
			return other, nil
		}
	}
	return "", err
}

// existingDir は、dir があれば dir を、なければ domain.ErrNotReady を返す。
func existingDir(dir string) (string, error) {
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("not fetched yet (%s): %w", dir, domain.ErrNotReady)
	}
	return dir, nil
}
