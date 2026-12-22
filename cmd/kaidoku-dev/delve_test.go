package main

import (
	"io"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// -delve-dir は Env に届き、Delve はその置き場の dlv を動かす。指定がなければ mise exec のまま。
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
		t.Error("without -delve-dir, delveConfig sets a Launcher (want the default mise exec)")
	}
	if _, err := parseAgentOptions([]string{"-credentials", "/c", "-component", "etcd", "-delve-dir", "tools/delve"}, io.Discard); err == nil {
		t.Error("parseAgentOptions accepted a relative -delve-dir")
	}
}

// Delve の置き場がなければ、ビルドのあとに何もしない。
func TestInstallDelveWithoutADirectory(t *testing.T) {
	f, err := installDelve("")
	if err != nil || f != nil {
		t.Errorf("installDelve(\"\") = %p, %v, want nil, nil", f, err)
	}
	if f, err := installDelve(t.TempDir()); err != nil || f == nil {
		t.Errorf("installDelve(dir) = %p, %v, want a step", f, err)
	}
}
