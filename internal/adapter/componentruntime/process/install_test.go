package process_test

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// builtBinary は、別の Runtime（ビルドのコンテナの役）で commit のソースをビルドし、計画の Binary のパスを返す。
func builtBinary(t *testing.T, commit string) string {
	t.Helper()
	dir := t.TempDir()
	writeSource(t, dir, componentSource)
	p := plan(good, source(t, dir, commit))
	builder := newRuntime(t, process.Config{}, definition(t, good))
	must(t, builder.Build(testContext(t), good, p, domain.Settings{}), "Build in the build box")
	return p.Binary
}

func lastBuild(t *testing.T, r *process.Runtime) domain.BuildStatus {
	t.Helper()
	st, err := r.LastBuild(testContext(t), good)
	must(t, err, "LastBuild")
	return st
}

// ほかのコンテナがビルドしたバイナリを取り込むと、次の Start はその複製と settings で起動する。
func TestInstallBuild(t *testing.T) {
	ctx := testContext(t)
	binary := builtBinary(t, "1111111111111111111111111111111111111111")
	r := newRuntime(t, process.Config{}, definition(t, good))
	settings := domain.Settings{Flags: map[string]string{"sample-flag": "10"}}

	must(t, r.InstallBuild(ctx, good, binary, settings), "InstallBuild")
	if st := lastBuild(t, r); st.Phase != domain.BuildSucceeded {
		t.Fatalf("LastBuild after InstallBuild = %+v, want succeeded", st)
	}
	state, err := r.State(ctx, good)
	must(t, err, "State")
	if state != domain.StateStopped {
		t.Errorf("state after InstallBuild = %s, want stopped", state)
	}
	p, err := r.Start(ctx, good)
	must(t, err, "Start")
	if got, want := runningBinary(t, p), hashFile(t, binary); got != want {
		t.Errorf("Start runs %s, want the installed binary %s", got, want)
	}
	if p.BinaryPath == binary {
		t.Errorf("Start runs the shared binary %s itself, want a copy", binary)
	}
	loaded, err := r.LoadedSettings(ctx, good)
	must(t, err, "LoadedSettings")
	if loaded.Flags["sample-flag"] != "10" {
		t.Errorf("LoadedSettings = %+v, want the installed settings", loaded)
	}
	if !hasLog(t, r, "install a build: "+binary) {
		t.Errorf("the build log does not show the installed binary %s", binary)
	}
}

// 取り込みに失敗したら、前に取り込んだビルドで起動する。動いているあいだの取り込みはプロセスを止めず、
// 次の Restart から使う。
func TestInstallBuildKeepsThePreviousBuild(t *testing.T) {
	ctx := testContext(t)
	first := builtBinary(t, "1111111111111111111111111111111111111111")
	second := builtBinary(t, "3333333333333333333333333333333333333333")
	r := newRuntime(t, process.Config{}, definition(t, good))
	must(t, r.InstallBuild(ctx, good, first, domain.Settings{}), "InstallBuild")

	missingBinary := filepath.Join(t.TempDir(), "missing")
	if err := r.InstallBuild(ctx, good, missingBinary, domain.Settings{}); err == nil {
		t.Fatal("InstallBuild of a missing binary succeeded")
	}
	if st := lastBuild(t, r); st.Phase != domain.BuildFailed || st.Reason == "" {
		t.Errorf("LastBuild after a failed install = %+v, want failed with a reason", st)
	}
	before, err := r.Start(ctx, good)
	must(t, err, "Start after a failed install")
	if got, want := runningBinary(t, before), hashFile(t, first); got != want {
		t.Fatalf("Start after a failed install runs %s, want the previous build %s", got, want)
	}

	must(t, r.InstallBuild(ctx, good, second, domain.Settings{}), "InstallBuild while running")
	state, err := r.State(ctx, good)
	must(t, err, "State")
	if state != domain.StateRunning {
		t.Errorf("state after installing while running = %s, want running", state)
	}
	if got, want := runningBinary(t, before), hashFile(t, first); got != want {
		t.Errorf("the running process changed to %s, want it kept on %s until Restart", got, want)
	}
	after, err := r.Restart(ctx, good)
	must(t, err, "Restart")
	if got, want := runningBinary(t, after), hashFile(t, second); got != want {
		t.Errorf("Restart runs %s, want the newly installed build %s", got, want)
	}
}

func TestInstallBuildRejectsBadArguments(t *testing.T) {
	ctx := testContext(t)
	r := newRuntime(t, process.Config{}, definition(t, good))
	if err := r.InstallBuild(ctx, good, "relative/binary", domain.Settings{}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("InstallBuild with a relative path: %v, want ErrInvalidArgument", err)
	}
	if err := r.InstallBuild(ctx, missing, "/bin/true", domain.Settings{}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("InstallBuild of an unknown component: %v, want ErrNotFound", err)
	}
}

// hasLog は、good のビルドのログに want を含む行があるかを返す。
func hasLog(t *testing.T, r *process.Runtime, want string) bool {
	t.Helper()
	ctx, cancel := context.WithCancel(testContext(t))
	defer cancel()
	lines, err := r.Logs(ctx, good, domain.LogBuild)
	must(t, err, "Logs")
	var got []string
	for {
		select {
		case l := <-lines:
			got = append(got, l.Text)
			if slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, want) }) {
				return true
			}
		case <-time.After(time.Second):
			return false
		}
	}
}

// ほかのコンテナでのビルドの始まりと失敗を記録すると、止まっているあいだはプロセスの状態も Build と同じに変わり、
// 失敗のあとの Start は前に取り込んだビルドで起動する。
func TestMarkBuildWhileStopped(t *testing.T) {
	ctx := testContext(t)
	first := builtBinary(t, "1111111111111111111111111111111111111111")
	r := newRuntime(t, process.Config{}, definition(t, good))
	must(t, r.InstallBuild(ctx, good, first, domain.Settings{}), "InstallBuild")

	must(t, r.MarkBuildRunning(ctx, good), "MarkBuildRunning")
	if st := lastBuild(t, r); st.Phase != domain.BuildRunning || st.Time.IsZero() {
		t.Errorf("LastBuild after MarkBuildRunning = %+v, want running with a time", st)
	}
	if state, err := r.State(ctx, good); err != nil || state != domain.StateBuilding {
		t.Errorf("state after MarkBuildRunning = %s, %v, want building", state, err)
	}

	must(t, r.MarkBuildFailed(ctx, good, "compile error"), "MarkBuildFailed")
	if st := lastBuild(t, r); st.Phase != domain.BuildFailed || st.Reason != "compile error" {
		t.Errorf("LastBuild after MarkBuildFailed = %+v, want failed with the reason", st)
	}
	if state, err := r.State(ctx, good); err != nil || state != domain.StateFailed {
		t.Errorf("state after MarkBuildFailed = %s, %v, want failed", state, err)
	}
	if !hasLog(t, r, "build failed: compile error") {
		t.Error("the build log does not show the failure")
	}
	p, err := r.Start(ctx, good)
	must(t, err, "Start after a failed build")
	if got, want := runningBinary(t, p), hashFile(t, first); got != want {
		t.Errorf("Start after a failed build runs %s, want the previous build %s", got, want)
	}
}

// 動いているあいだの記録は、ビルドの状態だけを変え、プロセスは動き続ける。
func TestMarkBuildWhileRunning(t *testing.T) {
	ctx := testContext(t)
	first := builtBinary(t, "1111111111111111111111111111111111111111")
	r := newRuntime(t, process.Config{}, definition(t, good))
	must(t, r.InstallBuild(ctx, good, first, domain.Settings{}), "InstallBuild")
	p, err := r.Start(ctx, good)
	must(t, err, "Start")

	must(t, r.MarkBuildRunning(ctx, good), "MarkBuildRunning")
	must(t, r.MarkBuildFailed(ctx, good, "compile error"), "MarkBuildFailed")
	if st := lastBuild(t, r); st.Phase != domain.BuildFailed || st.Reason != "compile error" {
		t.Errorf("LastBuild after MarkBuildFailed = %+v, want failed with the reason", st)
	}
	if state, err := r.State(ctx, good); err != nil || state != domain.StateRunning {
		t.Errorf("state after a failed build while running = %s, %v, want running", state, err)
	}
	if got, want := runningBinary(t, p), hashFile(t, first); got != want {
		t.Errorf("the running process changed to %s, want it kept on %s", got, want)
	}
}

func TestMarkBuildRejectsUnknownComponents(t *testing.T) {
	ctx := testContext(t)
	r := newRuntime(t, process.Config{}, definition(t, good))
	if err := r.MarkBuildRunning(ctx, missing); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("MarkBuildRunning of an unknown component: %v, want ErrNotFound", err)
	}
	if err := r.MarkBuildFailed(ctx, missing, "x"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("MarkBuildFailed of an unknown component: %v, want ErrNotFound", err)
	}
}
