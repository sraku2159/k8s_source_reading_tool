package main

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// -delve-dir は Env に届き、Delve はそのディレクトリの dlv を動かす。指定がなければ mise exec のまま。
func TestDelveDirReachesTheEnv(t *testing.T) {
	opts, err := parseAgentOptions([]string{"-credentials", "/c", "-component", "etcd", "-delve-dir", "/srv/kaidoku/tools/delve"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	env := agentEnv(opts, domain.AgentCredentials{}, "")
	if env.DelveDir != "/srv/kaidoku/tools/delve" {
		t.Fatalf("DelveDir = %q, want the -delve-dir", env.DelveDir)
	}
	cfg, err := delveConfig(env)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Launcher("v1.27.2"); !slices.Equal(got, []string{delve.InstalledPath("/srv/kaidoku/tools/delve", "v1.27.2")}) {
		t.Errorf("Launcher = %v, want the dlv in the Delve directory", got)
	}
	if cfg, err := delveConfig(Env{}); err != nil || cfg.Launcher != nil {
		t.Errorf("without -delve-dir, delveConfig sets a Launcher (want the default mise exec): %v", err)
	}
	if _, err := parseAgentOptions([]string{"-credentials", "/c", "-component", "etcd", "-delve-dir", "tools/delve"}, io.Discard); err == nil {
		t.Error("parseAgentOptions accepted a relative -delve-dir")
	}
}

// Delve のディレクトリがなければ、ビルドのあとに何もしない。
func TestInstallDelveWithoutADirectory(t *testing.T) {
	f, err := installDelve(Env{})
	if err != nil || f != nil {
		t.Errorf("installDelve(Env{}) = %p, %v, want nil, nil", f, err)
	}
	if f, err := installDelve(Env{DelveDir: t.TempDir()}); err != nil || f == nil {
		t.Errorf("installDelve(dir) = %p, %v, want a step", f, err)
	}
}

// ビルドのあとの手順は、外の定義のディレクトリを読み直してから Delve を選ぶ（ビルドのコンテナのエージェントは、ほかでは読み直さない）。
func TestInstallDelveRereadsTheDefinition(t *testing.T) {
	bin, dir, tools := t.TempDir(), writeDefinitions(t, nil), t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "mise"), []byte("#!/bin/sh\ntouch \"$GOBIN/dlv\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	env := Env{DelveDir: tools, Definitions: definitions.Open(dir)}
	install, err := installDelve(env)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := delveConfig(Env{Definitions: definitions.Open(writeDefinitions(t, map[string]string{"delve/x.yaml": delveYAML}))})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"v1.27.2", "v1.26.3"} {
		if err := install(t.Context(), domain.BuildPlan{Source: domain.BuildSource{GoVersion: "1.26.2"}}, io.Discard); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(delve.InstalledPath(tools, want)); err != nil {
			t.Errorf("Delve %s is not installed: %v", want, err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "delve"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "delve", "x.yaml"), []byte(delveYAML), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// アタッチする側も、同じ定義で同じ Delve を選ぶ。
	if got, err := cfg.Definition().VersionFor("go1.26.2"); err != nil || got != "v1.26.3" {
		t.Errorf("VersionFor = %q, %v, want v1.26.3", got, err)
	}
}

// 選ぶ Delve が変わったら、前のビルドを使い回さない（使い回すと、新しい Delve が入らない）。定義が同じなら使い回す。
func TestChangingDelveChangesTheBuildPlan(t *testing.T) {
	dir := writeDefinitions(t, nil)
	env := Env{Definitions: definitions.Open(dir)}
	b, err := withDelve(plainBuilder{}, env)
	if err != nil {
		t.Fatal(err)
	}
	plan := func(goVersion string) domain.BuildPlan {
		t.Helper()
		p, err := b.Plan(domain.BuildSource{GoVersion: goVersion, Resolved: domain.ResolvedSource{Commit: "abc"}}, "x")
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	before := plan("1.26.2")
	if !before.SameBuild(plan("1.26.2")) {
		t.Error("the same definition makes a different plan")
	}
	if err := os.CopyFS(dir, os.DirFS(writeDefinitions(t, map[string]string{"delve/x.yaml": delveYAML}))); err != nil {
		t.Fatal(err)
	}
	env.Definitions.Reload()
	if after := plan("1.26.2"); before.SameBuild(after) || !slices.Contains(after.Command.Env, "A=b") {
		t.Errorf("plans before %q and after %q changing Delve, want different ones that keep A=b", before.Command.Env, after.Command.Env)
	}
	// 追える Delve がなくても、計画は立てる。
	if got := plan("1.2.0").Command.Env; !slices.Equal(got, []string{"A=b"}) {
		t.Errorf("env = %q, want only A=b", got)
	}
}

type plainBuilder struct{}

func (plainBuilder) Plan(src domain.BuildSource, target string) (domain.BuildPlan, error) {
	return domain.BuildPlan{Source: src, Target: target, Command: domain.Command{Args: []string{"true"}, Env: []string{"A=b"}}}, nil
}
