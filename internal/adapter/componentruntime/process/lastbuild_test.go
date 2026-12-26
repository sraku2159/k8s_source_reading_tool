package process_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// ディレクトリを同じにして Runtime を作り直す（コンテナのエージェントが起動し直す）と、前に成功したビルドの複製と設定値で
// 起動でき、LastBuild は前の成功を返す（#385）。
func TestNewRestoresTheLastSuccessfulBuild(t *testing.T) {
	ctx := testContext(t)
	dir := t.TempDir()
	binary := builtBinary(t, "1111111111111111111111111111111111111111")
	settings := domain.Settings{Flags: map[string]string{"sample-flag": "10"}, FeatureGates: map[string]bool{"Sample": true}}

	first := newRuntime(t, process.Config{Dir: dir}, definition(t, good))
	must(t, first.InstallBuild(ctx, good, binary, settings), "InstallBuild")
	built := lastBuild(t, first)
	must(t, first.Close(), "Close")

	again := newRuntime(t, process.Config{Dir: dir}, definition(t, good))
	st := lastBuild(t, again)
	if st.Phase != domain.BuildSucceeded || !st.Time.Equal(built.Time) {
		t.Fatalf("LastBuild after New again = %+v, want succeeded at %s", st, built.Time)
	}
	p, err := again.Start(ctx, good)
	must(t, err, "Start with the restored build")
	if got, want := runningBinary(t, p), hashFile(t, binary); got != want {
		t.Errorf("Start runs %s, want the restored build %s", got, want)
	}
	loaded, err := again.LoadedSettings(ctx, good)
	must(t, err, "LoadedSettings")
	if loaded.Flags["sample-flag"] != "10" || !loaded.FeatureGates["Sample"] {
		t.Errorf("LoadedSettings = %+v, want the settings of the restored build", loaded)
	}
	if !hasLog(t, again, "use the last successful build: "+p.BinaryPath) {
		t.Errorf("the build log does not say which build was restored")
	}
}

// 失敗したビルドは記録しないので、作り直したあとは最後に成功したビルドになる。
func TestNewRestoresTheLastSuccessNotALaterFailure(t *testing.T) {
	ctx := testContext(t)
	dir := t.TempDir()
	binary := builtBinary(t, "1111111111111111111111111111111111111111")
	first := newRuntime(t, process.Config{Dir: dir}, definition(t, good))
	must(t, first.InstallBuild(ctx, good, binary, domain.Settings{}), "InstallBuild")
	if err := first.InstallBuild(ctx, good, filepath.Join(t.TempDir(), "missing"), domain.Settings{}); err == nil {
		t.Fatal("InstallBuild of a missing binary succeeded")
	}
	must(t, first.Close(), "Close")

	again := newRuntime(t, process.Config{Dir: dir}, definition(t, good))
	if st := lastBuild(t, again); st.Phase != domain.BuildSucceeded {
		t.Fatalf("LastBuild after New again = %+v, want the earlier success", st)
	}
	p, err := again.Start(ctx, good)
	must(t, err, "Start")
	if got, want := runningBinary(t, p), hashFile(t, binary); got != want {
		t.Errorf("Start runs %s, want the last successful build %s", got, want)
	}
}

// 使えない記録は読み戻さず、ビルドしていない状態にして、理由をビルドのログに残す。
func TestNewIgnoresAnUnusableRecord(t *testing.T) {
	cases := []struct {
		name  string
		spoil func(t *testing.T, record string)
	}{
		{"the copy is gone", func(t *testing.T, record string) {
			must(t, os.RemoveAll(filepath.Join(filepath.Dir(record), "builds")), "remove the copies")
		}},
		{"the record is broken", func(t *testing.T, record string) {
			must(t, os.WriteFile(record, []byte("{"), 0o644), "break the record")
		}},
		{"the record points outside the copies", func(t *testing.T, record string) {
			outside := filepath.Join(t.TempDir(), "elsewhere")
			must(t, os.WriteFile(outside, []byte("#!/bin/sh\n"), 0o755), "write a file outside")
			must(t, os.WriteFile(record, []byte(`{"binary":"`+outside+`","time":"2026-12-13T00:00:00Z"}`), 0o644), "rewrite the record")
		}},
		{"the record climbs out of the copies", func(t *testing.T, record string) {
			climb := filepath.Join(filepath.Dir(record), "builds", "build-x", "..", "..", "elsewhere")
			must(t, os.WriteFile(record, []byte(`{"binary":"`+climb+`","time":"2026-12-13T00:00:00Z"}`), 0o644), "rewrite the record")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := testContext(t)
			dir := t.TempDir()
			first := newRuntime(t, process.Config{Dir: dir}, definition(t, good))
			must(t, first.InstallBuild(ctx, good, builtBinary(t, "1111111111111111111111111111111111111111"), domain.Settings{}), "InstallBuild")
			must(t, first.Close(), "Close")
			tc.spoil(t, filepath.Join(dir, string(good), "last-build.json"))

			again := newRuntime(t, process.Config{Dir: dir}, definition(t, good))
			if st := lastBuild(t, again); st.Phase != domain.BuildNone {
				t.Errorf("LastBuild = %+v, want none", st)
			}
			if _, err := again.Start(ctx, good); !errors.Is(err, domain.ErrNotReady) {
				t.Errorf("Start = %v, want ErrNotReady", err)
			}
			if !hasLog(t, again, "ignore the record of the last successful build: ") {
				t.Errorf("the build log does not say why the record was ignored")
			}
		})
	}
}
