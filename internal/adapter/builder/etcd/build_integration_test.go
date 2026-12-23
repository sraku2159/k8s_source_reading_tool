//go:build integration

// このテストは、実際に etcd をビルドする。通常の go test（mise run test）では動かない。
//
// 動かし方（Go の版の取得と etcd の依存の取得にネットワークが要る）:
//
//	KAIDOKU_ETCD_SOURCES='3.6.8=/path/to/etcd-v3.6.8,3.7.0=/path/to/etcd-v3.7.0' \
//	  go test -tags integration -count=1 -v ./internal/adapter/builder/etcd/
//
// 各ディレクトリは、そのバージョンのタグをチェックアウトした etcd のリポジトリ。Go のバージョンは sourceversion.GoVersionRules で
// 読む（.go-version、go.mod、Makefile など）。etcd 3.5 以降（server/ のモジュール）と 3.4（直下の main）のどちらも確かめる。
// mise がない環境では、KAIDOKU_ETCD_USE_GOTOOLCHAIN=1 を付けると、`mise exec go@<バージョン> --` を
// `env GOTOOLCHAIN=go<バージョン>` に置き換えて実行する（同じバージョンの Go になる。Go 1.12.9 と 1.14 も取れた）。
// KAIDOKU_ETCD_USE_GOTOOLCHAIN=local なら、手元の go でビルドし、Go のバージョンは確かめない
// （Go 1.20 より前を求める etcd の形を確かめるとき）。
package etcd_test

import (
	"debug/elf"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/etcd"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceversion"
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
			goChoice, err := sourceversion.GoVersionRules().Read(func(name string) ([]byte, error) {
				return os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
			})
			if err != nil {
				t.Fatal(err)
			}
			goVersion := goChoice.Version
			toolchain := os.Getenv("KAIDOKU_ETCD_USE_GOTOOLCHAIN")
			goEnv := "GOTOOLCHAIN=go" + goVersion
			if toolchain == "local" {
				goEnv = "GOTOOLCHAIN=local"
			}
			// etcd 3.5 からはサーバが server/ のモジュール（go.etcd.io/etcd/server/v3）、3.4 は直下の go.etcd.io/etcd。
			server, gitSHA := "go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).", "go.etcd.io/etcd/api/v3/version.GitSHA"
			if _, err := os.Stat(filepath.Join(dir, "server", "go.mod")); err != nil {
				server, gitSHA = "go.etcd.io/etcd/etcdserver.(*EtcdServer).", "go.etcd.io/etcd/version.GitSHA"
			}
			commit := strings.TrimSpace(run(t, dir, nil, "git", "rev-parse", "HEAD"))
			src := domain.BuildSource{Resolved: domain.ResolvedSource{Commit: commit}, Dir: dir, GoVersion: goVersion}
			plan, err := etcd.Builder{}.Plan(src, etcd.Target)
			if err != nil {
				t.Fatal(err)
			}
			args := plan.Command.Args
			if toolchain != "" {
				// ["mise" "exec" "go@V" "--" ...] を ["env" "GOTOOLCHAIN=goV" ...] にする。
				args = append([]string{"env", goEnv}, args[4:]...)
			}
			_ = os.RemoveAll(filepath.Dir(plan.Binary))
			run(t, plan.Command.Dir, plan.Command.Env, args...)

			if rel, err := filepath.Rel(dir, plan.Binary); err != nil || strings.HasPrefix(rel, "..") {
				t.Errorf("binary %s is not inside the source directory %s", plan.Binary, dir)
			}
			if _, err := os.Stat(plan.Binary); err != nil {
				t.Fatalf("the plan says the binary is at %s, but: %v", plan.Binary, err)
			}
			f, err := elf.Open(plan.Binary)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			// 古い Go（1.14 など）は、圧縮した節に .zdebug_ の名前を付ける。
			if f.Section(".debug_info") == nil && f.Section(".zdebug_info") == nil {
				t.Error("the binary has no DWARF debug info")
			}
			syms, err := f.Symbols()
			if err != nil {
				t.Fatalf("the binary has no symbol table: %v", err)
			}
			names := map[string]bool{}
			for _, s := range syms {
				names[s.Name] = true
			}
			// Txn は etcd のサーバの関数。etcd 3.5 以降のルートの dummy.go のバイナリにはない。
			if !names[server+"Txn"] {
				t.Errorf("the binary has no symbol %sTxn; is it the server module?", server)
			}
			// raftRequest は、最適化ありのビルド（v3.6.8）ではインライン化される小さな関数。
			// -N -l なら独立した記号として残る。
			if !names[server+"raftRequest"] {
				t.Errorf("the binary has no symbol %sraftRequest; was it built with inlining enabled?", server)
			}
			if domain.CompareGoVersions(goVersion, "1.18") < 0 {
				return // ビルドの引数がバイナリに残るのは Go 1.18 から（https://go.dev/doc/go1.18#go-version）。
			}
			out := run(t, dir, []string{goEnv}, "go", "version", "-m", plan.Binary)
			if toolchain != "local" && !strings.Contains(out, "go"+goVersion) {
				t.Errorf("binary was not built with Go %s:\n%s", goVersion, out)
			}
			if !strings.Contains(out, `-gcflags="all=-N -l"`) {
				t.Errorf("binary build info has no -N -l:\n%s", out)
			}
			if want := "-ldflags=-X=" + gitSHA + "=" + commit[:7]; !strings.Contains(out, want+"\n") {
				t.Errorf("build info has no %q:\n%s", want, out)
			}
			if strings.Contains(out, "-trimpath=true") {
				t.Errorf("binary was built with -trimpath:\n%s", out)
			}
		})
	}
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
