package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	catalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceversion"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestFlagDocRegistration(t *testing.T) {
	env := Env{WorkDir: t.TempDir()}
	if _, err := flagDocSources.Select(env, map[string]string{"flagdocsource": "help"}); err != nil {
		t.Errorf("flagdocsource=help: %v", err)
	}
}

// buildPlanner は、usecase.Cluster と同じディレクトリから計画を作る。
func TestBuildPlanner(t *testing.T) {
	workDir := t.TempDir()
	catalog, err := catalogfake.New(catalogfake.ControlPlane()...)
	if err != nil {
		t.Fatal(err)
	}
	builderSet, err := builders.All(Env{WorkDir: workDir})
	if err != nil {
		t.Fatal(err)
	}
	p := buildPlanner{catalog: catalog, builders: builderSet, goVersions: sourceversion.GoVersionRules, workDir: workDir}
	ctx := t.Context()
	const commit = "0123456789012345678901234567890123456789"
	src := domain.ResolvedSource{Commit: commit}
	if _, err := p.Plan(ctx, "kube-apiserver", src); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("Plan before the source is fetched: %v, want ErrNotReady", err)
	}
	def, err := catalog.Get(ctx, "kube-apiserver")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(workDir, "source", string(def.Source), commit)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".go-version"), []byte("1.26.2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	plan, err := p.Plan(ctx, "kube-apiserver", src)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Source.Dir != dir || plan.Source.GoVersion != "1.26.2" || filepath.Dir(filepath.Dir(filepath.Dir(plan.Binary))) != dir {
		t.Errorf("Plan = %+v, want the source in %s", plan, dir)
	}
	// ビルドの対象は、usecase.Cluster と同じく、取り出したソースにあるファイルで選ぶ。
	moved := def
	moved.DependsOn, moved.Connections = nil, nil
	moved.BuildTargets = []domain.Candidate[string]{
		{ID: "absent", When: []domain.Condition{{Fact: "file:gone", Op: domain.OpPresent}}, Value: "gone/cmd/kube-apiserver"},
		{ID: "present", When: []domain.Condition{{Fact: "file:.go-version", Op: domain.OpPresent}}, Value: "plugin/cmd/kube-apiserver"},
	}
	movedCatalog, err := catalogfake.New(moved)
	if err != nil {
		t.Fatal(err)
	}
	if plan, err := (buildPlanner{catalog: movedCatalog, builders: builderSet, goVersions: sourceversion.GoVersionRules, workDir: workDir}).Plan(ctx, "kube-apiserver", src); err != nil || plan.Target != "plugin/cmd/kube-apiserver" {
		t.Errorf("Plan with candidate targets = %q, %v, want plugin/cmd/kube-apiserver", plan.Target, err)
	}
	// ビルドしたあとで、外の定義がソースの名前を変えても、同じコミットのソースを見つける。
	def.Source, def.DependsOn, def.Connections = "renamed", nil, nil
	renamed, err := catalogfake.New(def)
	if err != nil {
		t.Fatal(err)
	}
	if plan, err := (buildPlanner{catalog: renamed, builders: builderSet, goVersions: sourceversion.GoVersionRules, workDir: workDir}).Plan(ctx, "kube-apiserver", src); err != nil || plan.Source.Dir != dir {
		t.Errorf("Plan after the source was renamed = %+v, %v, want the source in %s", plan, err, dir)
	}
	if _, err := p.Plan(ctx, "kube-apiserver", domain.ResolvedSource{Commit: "../x"}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Plan with a commit that is not a directory name: %v", err)
	}
	if _, err := p.Plan(ctx, "unknown", src); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Plan of an unknown component: %v", err)
	}
	tree := domain.ResolvedSource{Commit: commit, WorkTree: dir}
	if plan, err := p.Plan(ctx, "kube-apiserver", tree); err != nil || plan.Source.Dir != dir {
		t.Errorf("Plan of a working tree = %+v, %v", plan, err)
	}
	if _, err := p.Plan(ctx, "kube-apiserver", domain.ResolvedSource{Commit: commit, WorkTree: "rel/tree"}); !errors.Is(err, domain.ErrInvalidPath) {
		t.Errorf("Plan of a relative working tree: %v, want ErrInvalidPath", err)
	}
}
