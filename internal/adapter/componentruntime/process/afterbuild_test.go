package process_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// ビルドのコマンドが成功すると、AfterBuild がその計画で呼ばれ、書いたものがビルドのログに出る。
func TestAfterBuildRunsAfterASuccessfulBuild(t *testing.T) {
	dir := t.TempDir()
	writeSource(t, dir, componentSource)
	p := plan(good, source(t, dir, "1111111111111111111111111111111111111111"))
	var got []domain.BuildPlan
	r := newRuntime(t, process.Config{AfterBuild: func(_ context.Context, plan domain.BuildPlan, out io.Writer) error {
		got = append(got, plan)
		fmt.Fprintln(out, "after the build of", plan.Target)
		return nil
	}}, definition(t, good))
	must(t, r.Build(testContext(t), good, p, domain.Settings{}), "Build")
	if len(got) != 1 || got[0].Binary != p.Binary || got[0].Source.GoVersion != p.Source.GoVersion {
		t.Errorf("AfterBuild calls = %+v, want once with the plan", got)
	}
	if !hasLog(t, r, "after the build of "+p.Target) {
		t.Error("the build log does not show what AfterBuild wrote")
	}
}

// AfterBuild が失敗したらビルドの失敗にし、成功したビルドの結果は残さない。ビルドのコマンドが失敗したら呼ばない。
func TestAfterBuildFailureFailsTheBuild(t *testing.T) {
	dir := t.TempDir()
	writeSource(t, dir, componentSource)
	p := plan(good, source(t, dir, "1111111111111111111111111111111111111111"))
	r := newRuntime(t, process.Config{AfterBuild: func(context.Context, domain.BuildPlan, io.Writer) error {
		return errors.New("no Delve for this Go")
	}}, definition(t, good))
	if err := r.Build(testContext(t), good, p, domain.Settings{}); err == nil {
		t.Fatal("Build succeeded though AfterBuild failed")
	}
	if st := lastBuild(t, r); st.Phase != domain.BuildFailed {
		t.Errorf("LastBuild = %+v, want failed", st)
	}

	brokenDir := t.TempDir()
	writeSource(t, brokenDir, "package main\n\nfunc main() { undefined() }\n")
	called := false
	r = newRuntime(t, process.Config{AfterBuild: func(context.Context, domain.BuildPlan, io.Writer) error {
		called = true
		return nil
	}}, definition(t, good))
	_ = r.Build(testContext(t), good, plan(good, source(t, brokenDir, "2222222222222222222222222222222222222222")), domain.Settings{})
	if called {
		t.Error("AfterBuild ran after a failed build command")
	}
}
