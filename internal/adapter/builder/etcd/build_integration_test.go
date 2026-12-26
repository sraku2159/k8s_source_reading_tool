//go:build integration

// このテストは、実際に etcd をビルドする。通常の go test（mise run test）では動かない。
//
// 動かし方（Go のバージョンの取得と etcd の依存の取得にネットワークが要る）:
//
//	KAIDOKU_ETCD_SOURCES='3.6.8=/path/to/etcd-v3.6.8,3.7.0=/path/to/etcd-v3.7.0' \
//	  go test -tags integration -count=1 -v ./internal/adapter/builder/etcd/
//
// 各ディレクトリは、そのバージョンのタグをチェックアウトした etcd のリポジトリ。Go のバージョンは sourceversion.GoVersionRules で
// 読む（.go-version、go.mod、Makefile など）。etcd 3.5 以降（server/ のモジュール）、3.4（直下の main）、3.0 から 3.3（GOPATH）のどれも確かめる。
// git のコマンドで、コミットと、ビルドがソースを変えないことを見る（.git を別の場所に置いたなら、環境変数 GIT_DIR で渡す）。
// mise がない環境では、KAIDOKU_ETCD_USE_GOTOOLCHAIN=1 を付けると、`mise exec go@<バージョン> --` を
// そのバージョンの Go を PATH の先頭に置いて実行する（`GOTOOLCHAIN=go<バージョン>` で取る。Go 1.8.7、1.12.9、1.14 も取れた）。
// KAIDOKU_ETCD_USE_GOTOOLCHAIN=local なら、手元の go でビルドし、Go のバージョンは確かめない
// （Go 1.20 より前を求める etcd の形を確かめるとき）。
package etcd_test

import (
	"bytes"
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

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
			// etcd 3.5 からはサーバが server/ のモジュール（go.etcd.io/etcd/server/v3）、3.4 は直下の go.etcd.io/etcd。
			server, gitSHA := "go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).", "go.etcd.io/etcd/api/v3/version.GitSHA"
			// inlinable は、最適化ありのビルド（v3.6.8）ではインライン化される小さな関数。-N -l なら独立した記号として残る。
			inlinable := server + "raftRequest"
			if !exists(dir, "server/go.mod") {
				server, gitSHA = "go.etcd.io/etcd/etcdserver.(*EtcdServer).", "go.etcd.io/etcd/version.GitSHA"
				inlinable = server + "raftRequest"
			}
			if !exists(dir, "go.mod") {
				server, gitSHA = "github.com/coreos/etcd/etcdserver.(*EtcdServer).", "github.com/coreos/etcd/version.GitSHA"
				inlinable = "github.com/coreos/etcd/raft.IsEmptySnap"
			}
			commit := strings.TrimSpace(run(t, dir, nil, "git", "rev-parse", "HEAD"))
			src := domain.BuildSource{Resolved: domain.ResolvedSource{Commit: commit}, Dir: dir, GoVersion: goVersion}
			plan, err := etcd.Builder{}.Plan(src, etcd.Target)
			if err != nil {
				t.Fatal(err)
			}
			args := plan.Command.Args
			if toolchain != "" {
				// 計画の、-- までの部分（mise exec go@V --）を、使う Go を決める環境変数に置き換える。go test が渡す GOROOT は使わない。
				args = slices.Concat([]string{"env", "-u", "GOROOT", "GOTOOLCHAIN=local", "PATH=" + goPath(t, toolchain, goVersion)}, args[slices.Index(args, "--")+1:])
			}
			_ = os.RemoveAll(filepath.Dir(plan.Binary))
			before := sourceStatus(t, dir)
			run(t, plan.Command.Dir, plan.Command.Env, args...)
			if after := sourceStatus(t, dir); after != before {
				t.Errorf("the build changed the source: git status = %q, want %q", after, before)
			}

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
			// 古い Go（1.14 など）は、圧縮したセクションに .zdebug_ の名前を付ける。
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
			if !names[inlinable] {
				t.Errorf("the binary has no symbol %s; was it built with inlining enabled?", inlinable)
			}
			version := run(t, dir, unsupportedArch, plan.Binary, "--version")
			if !strings.Contains(version, "Git SHA: "+commit[:7]+"\n") {
				t.Errorf("etcd --version has no Git SHA %s:\n%s", commit[:7], version)
			}
			if toolchain != "local" && !strings.Contains(version, "Go Version: go"+goVersion+"\n") {
				t.Errorf("binary was not built with Go %s:\n%s", goVersion, version)
			}
			checkHealth(t, plan.Binary)
			if domain.CompareGoVersions(goVersion, "1.18") < 0 {
				return // ビルドの引数がバイナリに残るのは Go 1.18 から（https://go.dev/doc/go1.18#go-version）。
			}
			out := run(t, dir, nil, "go", "version", "-m", plan.Binary)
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

// goPath は、mise の代わりに使う PATH を返す。toolchain が local なら手元の PATH、ほかなら Go goVersion を取って先頭に置く。計画のコマンドに
// GOTOOLCHAIN を渡すだけでは、GOPATH の形（GO111MODULE=off）で切り替わらない。
func goPath(t *testing.T, toolchain, goVersion string) string {
	t.Helper()
	if toolchain == "local" {
		return os.Getenv("PATH")
	}
	root := run(t, t.TempDir(), nil, "env", "-u", "GOROOT", "GOTOOLCHAIN=go"+goVersion, "go", "env", "GOROOT")
	return filepath.Join(strings.TrimSpace(root), "bin") + string(os.PathListSeparator) + os.Getenv("PATH")
}

func exists(dir, name string) bool {
	_, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name)))
	return err == nil
}

// sourceStatus は、dir のソースのうち、コミットと違うファイルを git に聞く。このツールのディレクトリは除く。
func sourceStatus(t *testing.T, dir string) string {
	t.Helper()
	return run(t, dir, nil, "git", "--work-tree=.", "status", "--porcelain", "--ignored", "--", ".", ":(exclude)"+etcd.OutputDir)
}

// unsupportedArch は、etcd が正式に対応する前のアーキテクチャでも起動させる環境変数（起動のときは components.yaml が決める）。
var unsupportedArch = []string{"ETCD_UNSUPPORTED_ARCH=" + runtime.GOARCH}

// checkHealth は、バイナリを一時的なデータのディレクトリで起動し、/health が答えることを確かめる。
func checkHealth(t *testing.T, binary string) {
	t.Helper()
	client, peer := "http://"+freeAddr(t), "http://"+freeAddr(t)
	cmd := exec.Command(binary, "--data-dir="+t.TempDir(),
		"--listen-client-urls="+client, "--advertise-client-urls="+client,
		"--listen-peer-urls="+peer, "--initial-advertise-peer-urls="+peer, "--initial-cluster=default="+peer)
	cmd.Env = append(os.Environ(), unsupportedArch...)
	var log bytes.Buffer
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	last := errors.New("not tried")
	for deadline := time.Now().Add(30 * time.Second); last != nil && time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		last = health(client + "/health")
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	if last != nil {
		t.Errorf("%s did not become healthy: %v\n%s", binary, last, log.String())
	}
}

func health(url string) error {
	res, err := http.Get(url)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), "true") {
		return fmt.Errorf("%s: %s", res.Status, body)
	}
	return nil
}

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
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
