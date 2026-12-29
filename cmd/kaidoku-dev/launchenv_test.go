package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// unsupportedEtcd は、対応していない arm64 で動かした etcd v3.4 の代わりをする。環境変数がなければ、本物と同じ文を出して終わる。
// あれば、--help に答え、知らない起動オプションを断る。
const unsupportedEtcd = `#!/bin/sh
if [ "$ETCD_UNSUPPORTED_ARCH" != arm64 ]; then
  echo "etcd on unsupported platform without ETCD_UNSUPPORTED_ARCH=arm64 set"
  exit 1
fi
case "$1" in
--help) printf 'Member:\n  --name %s\n    Human-readable name for this member.\n' "'default'" ;;
--name=) echo "flag: help requested" >&2; exit 2 ;;
*) name=${1%=}; echo "flag provided but not defined: -${name#--}" >&2; exit 2 ;;
esac
`

// etcd のデフォルトの定義の環境変数は、起動オプションを調べるときにも渡る。渡さなければ、arm64 の etcd v3.4 の起動オプションは
// 1つも分からない。
func TestFlagSourcesUseTheLaunchEnvironment(t *testing.T) {
	const commit = "0123456789012345678901234567890123456789"
	env := Env{WorkDir: t.TempDir()}
	target := domain.FactTarget{Component: "etcd", Source: domain.ResolvedSource{Commit: commit}}
	dir := filepath.Join(env.WorkDir, "source", "etcd", commit)
	write := func(path, body string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "go.mod"), "module go.etcd.io/etcd\n\ngo 1.12\n", 0o644)
	write(filepath.Join(dir, ".go-version"), "1.12.17\n", 0o644)
	locate, err := locateBinary(env)
	if err != nil {
		t.Fatal(err)
	}
	binary, err := locate(t.Context(), target)
	if err != nil {
		t.Fatal(err)
	}
	write(binary, unsupportedEtcd, 0o755)

	environ, err := newLaunchEnviron(env)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := environ(t.Context(), target); err != nil || !slices.Equal(got, []string{"ETCD_UNSUPPORTED_ARCH=arm64"}) {
		t.Errorf("environment = %q, %v", got, err)
	}
	flags, err := flagDocSources.Select(env, nil)
	if err != nil {
		t.Fatal(err)
	}
	if docs, err := flags.Flags(t.Context(), "etcd", target.Source); err != nil || len(docs) != 1 || docs[0].Name != "name" {
		t.Errorf("Flags = %+v, %v, want --name", docs, err)
	}
	probe, err := factSources.Select(env, map[string]string{factSources.point: "flagprobe"})
	if err != nil {
		t.Fatal(err)
	}
	facts, err := probe.Facts(t.Context(), target, []domain.FactKey{"flag-accepted:--name", "flag-accepted:--gone"})
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[domain.FactKey]domain.FactState{"flag-accepted:--name": domain.FactPresent, "flag-accepted:--gone": domain.FactAbsent} {
		if got, reason := facts.State(key); got != want {
			t.Errorf("%s = %s %q, want %s", key, got, reason, want)
		}
	}
}
