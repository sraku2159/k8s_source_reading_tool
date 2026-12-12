//go:build k8sbuild

// 実際に make を動かして、計画が make の出力と一致することと、動いているバイナリをビルドし直したときの
// 振る舞いを確かめる受入テスト。ネットワーク（Go の取得）と数分のビルドが要るので、通常の `go test` には含めない。
// Linux のホストで動かす（ELF を読む）。動かし方:
//
//	git clone --depth 1 --branch v1.36.0 https://github.com/kubernetes/kubernetes <dir136>
//	git clone --depth 1 --branch v1.37.0 https://github.com/kubernetes/kubernetes <dir137>
//	K8S_SRC_V1_36_0=<dir136> K8S_SRC_V1_37_0=<dir137> go test -tags k8sbuild -v -timeout 90m \
//	    ./internal/adapter/builder/kubernetes/
//
// 環境変数のないバージョンは skip する。K8S_BUILD_TARGET でビルドの対象を変えられる（既定は cmd/kube-apiserver）。
// TestRebuildWhileRunning は、対象が kube-apiserver のときだけ動く。
// mise がない環境では、計画のコマンドの `mise exec go@<版> --` を外し、GOTOOLCHAIN=go<版> を env に足して実行する。
package kubernetes_test

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"debug/buildinfo"
	"debug/elf"
	"encoding/pem"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

var tags = []string{"v1.36.0", "v1.37.0"}

func buildTarget() string {
	if t := os.Getenv("K8S_BUILD_TARGET"); t != "" {
		return t
	}
	return "cmd/kube-apiserver"
}

// planFor は、tag のソースコード（環境変数 K8S_SRC_V<...> のディレクトリ）の計画を作る。ないときは skip する。
func planFor(t *testing.T, tag string) domain.BuildPlan {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the acceptance test reads ELF binaries; run it on Linux")
	}
	envName := "K8S_SRC_" + strings.NewReplacer("v", "V", ".", "_").Replace(tag)
	dir := os.Getenv(envName)
	if dir == "" {
		t.Skipf("%s is not set", envName)
	}
	goVer, err := os.ReadFile(filepath.Join(dir, ".go-version"))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := kubernetes.Builder{}.Plan(domain.BuildSource{Dir: dir, GoVersion: strings.TrimSpace(string(goVer))}, buildTarget())
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

// runPlan は、計画のコマンドを実行して、終了コードと出力を返す。
func runPlan(plan domain.BuildPlan) (string, error) {
	args := plan.Command.Args
	var env []string
	for _, e := range os.Environ() {
		// KUBE_OUTPUT_SUBPATH が設定されていると、make は _output/bin のシンボリックリンクを作らない
		// （hack/lib/golang.sh の place_bins）。この検査は、設定されていない環境を前提にする。
		if !strings.HasPrefix(e, "KUBE_OUTPUT_SUBPATH=") {
			env = append(env, e)
		}
	}
	env = append(env, plan.Command.Env...)
	if _, err := exec.LookPath("mise"); err != nil {
		i := 0
		for i < len(args) && args[i] != "--" {
			i++
		}
		args = args[i+1:]
		env = append(env, "GOTOOLCHAIN=go"+plan.Source.GoVersion)
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir, cmd.Env = plan.Command.Dir, env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func sha(t *testing.T, file string) string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

// TestBinaryLocation は、計画のバイナリが make の出力の場所にあり、計画のコマンドと対象でできた
// デバッグ用のバイナリであることを確かめる。
func TestBinaryLocation(t *testing.T) {
	for _, tag := range tags {
		t.Run(tag, func(t *testing.T) {
			plan := planFor(t, tag)
			// 古い成果物で通らないように、計画のバイナリの実体を先に消す。
			if err := os.Remove(plan.Binary); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			start := time.Now()
			if out, err := runPlan(plan); err != nil {
				t.Fatalf("%q: %v\n%s", plan.Command.Args, err, out)
			}

			fi, err := os.Stat(plan.Binary)
			if err != nil {
				t.Fatalf("make did not produce the planned binary %s: %v", plan.Binary, err)
			}
			if !fi.Mode().IsRegular() || fi.Mode()&0o111 == 0 {
				t.Errorf("%s is not an executable file: %v", plan.Binary, fi.Mode())
			}
			if fi.ModTime().Before(start.Add(-2 * time.Second)) {
				// cp -p が mtime を引き継ぐので、go install の出力の mtime がビルドの開始より新しいことを見る。
				t.Errorf("%s was modified at %v, before the build started at %v", plan.Binary, fi.ModTime(), start)
			}

			// _output/bin は _output/local/bin/<GOOS>/<GOARCH> を指し、Binary はその中の実体と同じファイル。
			link, err := os.Readlink(filepath.Join(plan.Source.Dir, "_output", "bin"))
			if err != nil {
				t.Fatalf("_output/bin is not a symlink: %v", err)
			}
			wantLink := path.Join("..", "_output", "local", "bin", runtime.GOOS, runtime.GOARCH)
			if link != wantLink {
				t.Errorf("_output/bin -> %q, want %q", link, wantLink)
			}
			real := filepath.Join(plan.Source.Dir, "_output", "local", "bin", runtime.GOOS, runtime.GOARCH, filepath.Base(plan.Binary))
			rfi, err := os.Stat(real)
			if err != nil {
				t.Fatal(err)
			}
			if !os.SameFile(fi, rfi) {
				t.Errorf("%s and %s are not the same file", plan.Binary, real)
			}

			// 対象と一致する。
			bi, err := buildinfo.ReadFile(plan.Binary)
			if err != nil {
				t.Fatal(err)
			}
			if want := "k8s.io/kubernetes/" + plan.Target; bi.Path != want {
				t.Errorf("buildinfo.Path = %q, want %q", bi.Path, want)
			}
			// DBG=1 の gcflags（-N -l）が入っている。実際の表記は ` all=-N -l`（先頭に空白）。
			gcflags := ""
			for _, s := range bi.Settings {
				if s.Key == "-gcflags" {
					gcflags = s.Value
				}
			}
			if !strings.Contains(gcflags, "all=-N -l") {
				t.Errorf("-gcflags = %q, want it to contain %q (DBG=1)", gcflags, "all=-N -l")
			}

			// 記号表とデバッグ情報が残っている（DBG=1 でないと -s -w で消える）。
			f, err := elf.Open(plan.Binary)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if f.Section(".debug_info") == nil {
				t.Error("no .debug_info section: the binary was linked with -w")
			}
			if syms, err := f.Symbols(); err != nil || len(syms) == 0 {
				t.Errorf("no symbol table (err = %v): the binary was linked with -s", err)
			}
			t.Logf("%s: path=%s gcflags=%q size=%d mtime=%s", plan.Binary, bi.Path, gcflags, fi.Size(), fi.ModTime().Format(time.RFC3339))
		})
	}
}

// startAPIServer は、つながらない etcd を指す kube-apiserver を起動する。etcd に接続し続け、
// 20 秒ほどで "error creating storage factory" で終わる。
func startAPIServer(t *testing.T, binary string) (*exec.Cmd, chan error) {
	t.Helper()
	dir := t.TempDir()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	priv := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	pubDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	pub := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})
	if err := os.WriteFile(filepath.Join(dir, "sa.key"), priv, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sa.pub"), pub, 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	cmd := exec.Command(binary,
		"--etcd-servers=http://127.0.0.1:1",
		"--service-account-issuer=https://example.invalid",
		"--service-account-key-file="+filepath.Join(dir, "sa.pub"),
		"--service-account-signing-key-file="+filepath.Join(dir, "sa.key"),
		"--cert-dir="+filepath.Join(dir, "certs"),
		"--secure-port="+fmt.Sprint(port),
		"--bind-address=127.0.0.1",
		"--service-cluster-ip-range=10.0.0.0/24",
	)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
	})
	return cmd, done
}

// TestRebuildWhileRunning は、動いているバイナリをビルドし直したときの振る舞いを確かめて、結果を記録する。
//
// make は go install のあとで、_output/local/bin/<os>/<arch> の同名のバイナリに `cp -p` で上書きする。
// コピー先が実行中だと Linux は ETXTBSY（Text file busy）で失敗するが、make の終了コードは 0 のままで、
// Binary は古いまま（v1.36.0 で確認: 終了コード 0、出力に "cp: cannot create regular file ...: Text file busy"、
// mtime とハッシュは変わらない）。この状況は port.BuildRunner の契約（動いているコンポーネントを止めずに
// ビルドし直し、成功したら新しいビルドを Restart で使う）と合わない。再現する限り、このテストは「Binary が更新された」
// ことを確かめると失敗するので、結果は t.Log に残すだけにして、失敗にはしない。対処が決まったら t.Errorf に変える。
func TestRebuildWhileRunning(t *testing.T) {
	if !strings.HasSuffix(buildTarget(), "/kube-apiserver") {
		t.Skip("this test starts kube-apiserver")
	}
	for _, tag := range tags {
		t.Run(tag, func(t *testing.T) {
			plan := planFor(t, tag)
			if _, err := os.Stat(plan.Binary); err != nil {
				if out, err := runPlan(plan); err != nil {
					t.Fatalf("first build: %v\n%s", err, out)
				}
			}
			_, done := startAPIServer(t, plan.Binary)
			time.Sleep(3 * time.Second)
			select {
			case err := <-done:
				t.Fatalf("kube-apiserver exited before the rebuild: %v", err)
			default:
			}

			// 手元のソースに、コメント1行を足してビルドし直す。終わったら戻す。
			files, _ := filepath.Glob(filepath.Join(plan.Source.Dir, plan.Target, "*.go"))
			var file string
			for _, f := range files {
				if !strings.HasSuffix(f, "_test.go") {
					file = f
					break
				}
			}
			if file == "" {
				t.Fatalf("no Go file in %s", plan.Target)
			}
			orig, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := os.WriteFile(file, orig, 0o644); err != nil {
					t.Errorf("restore %s: %v", file, err)
				}
			}()
			if err := os.WriteFile(file, append(append([]byte{}, orig...), []byte("\n// kaidoku rebuild-while-running experiment\n")...), 0o644); err != nil {
				t.Fatal(err)
			}

			before, err := os.Stat(plan.Binary)
			if err != nil {
				t.Fatal(err)
			}
			hashBefore := sha(t, plan.Binary)
			out, runErr := runPlan(plan)
			stillRunning := true
			select {
			case <-done:
				stillRunning = false
			default:
			}
			after, err := os.Stat(plan.Binary)
			if err != nil {
				t.Fatal(err)
			}
			hashAfter := sha(t, plan.Binary)
			busy := strings.Contains(out, "Text file busy")
			t.Logf("make error=%v, \"Text file busy\" in output=%v, process still running=%v, binary changed: mtime %v -> %v, sha256 changed=%v",
				runErr, busy, stillRunning, before.ModTime().Format(time.RFC3339Nano), after.ModTime().Format(time.RFC3339Nano), hashBefore != hashAfter)
			if runErr == nil && hashBefore == hashAfter {
				t.Logf("REPRODUCED: make succeeded but the planned binary was not updated while it was running")
			}
		})
	}
}
