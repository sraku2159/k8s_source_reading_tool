//go:build integration

// このテストは、実際に etcd をビルドする。通常の go test（mise run test）では動かない。
//
// 動かし方（Go の版の取得と etcd の依存の取得にネットワークが要る）:
//
//	KAIDOKU_ETCD_SOURCES='3.6.8=/path/to/etcd-v3.6.8,3.7.0=/path/to/etcd-v3.7.0' \
//	  go test -tags integration -count=1 -v ./internal/adapter/builder/etcd/
//
// 各ディレクトリは、その版のタグをチェックアウトした etcd のリポジトリ。Go の版はその中の .go-version を読む。
// mise がない環境では、KAIDOKU_ETCD_USE_GOTOOLCHAIN=1 を付けると、`mise exec go@<版> --` を
// `env GOTOOLCHAIN=go<版>` に置き換えて実行する（同じ版の Go になる）。
package etcd_test

import (
	"debug/elf"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/etcd"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestBuildMatchesPlan(t *testing.T) {
	spec := os.Getenv("KAIDOKU_ETCD_SOURCES")
	if spec == "" {
		t.Skip("KAIDOKU_ETCD_SOURCES is not set")
	}
	for _, item := range strings.Split(spec, ",") {
		version, dir, ok := strings.Cut(item, "=")
		if !ok {
			t.Fatalf("bad KAIDOKU_ETCD_SOURCES item %q", item)
		}
		t.Run("v"+version, func(t *testing.T) {
			goVersion := readGoVersion(t, dir)
			commit := strings.TrimSpace(run(t, dir, nil, "git", "rev-parse", "HEAD"))
			src := domain.BuildSource{Resolved: domain.ResolvedSource{Commit: commit}, Dir: dir, GoVersion: goVersion}
			plan, err := etcd.Builder{}.Plan(src, etcd.Target)
			if err != nil {
				t.Fatal(err)
			}
			args := plan.Command.Args
			if os.Getenv("KAIDOKU_ETCD_USE_GOTOOLCHAIN") != "" {
				// ["mise" "exec" "go@V" "--" ...] を ["env" "GOTOOLCHAIN=goV" ...] にする。
				args = append([]string{"env", "GOTOOLCHAIN=go" + goVersion}, args[4:]...)
			}
			_ = os.RemoveAll(filepath.Dir(plan.Binary))
			run(t, plan.Command.Dir, plan.Command.Env, args...)

			if _, err := os.Stat(plan.Binary); err != nil {
				t.Fatalf("the plan says the binary is at %s, but: %v", plan.Binary, err)
			}
			f, err := elf.Open(plan.Binary)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if f.Section(".debug_info") == nil {
				t.Error("the binary has no DWARF debug info")
			}
			if _, err := f.Symbols(); err != nil {
				t.Errorf("the binary has no symbol table: %v", err)
			}
			out := run(t, dir, []string{"GOTOOLCHAIN=go" + goVersion}, "go", "version", "-m", plan.Binary)
			if !strings.Contains(out, "go"+goVersion) {
				t.Errorf("binary was not built with Go %s:\n%s", goVersion, out)
			}
			if !strings.Contains(out, `-gcflags="all=-N -l"`) {
				t.Errorf("binary build info has no -N -l:\n%s", out)
			}
			if strings.Contains(out, "-trimpath=true") {
				t.Errorf("binary was built with -trimpath:\n%s", out)
			}
		})
	}
}

func readGoVersion(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, ".go-version"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func run(t *testing.T, dir string, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%q in %s: %v\n%s", args, dir, err, out)
	}
	return string(out)
}
