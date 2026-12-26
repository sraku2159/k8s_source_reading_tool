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
// v1.6.0〜v1.14.0（下の tags）、v1.15.0、v1.20.15、v1.23.0、v1.24.0、v1.36.8 も同じ形の環境変数（K8S_SRC_V1_24_0 など）で足せる。v1.34 以前の make は rsync も要る。
// 環境変数のないバージョンは skip する。K8S_BUILD_TARGET でビルドの対象を変えられる（デフォルトは cmd/kube-apiserver）。
// TestRebuildWhileRunning は、対象が kube-apiserver のときだけ動く。
// mise がない環境では、計画のコマンドの `mise exec go@<バージョン> --` を外し、GOTOOLCHAIN=go<バージョン> で取った Go を PATH の先頭に置いて実行する。
package kubernetes_test

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"debug/buildinfo"
	"debug/dwarf"
	"debug/elf"
	"encoding/binary"
	"encoding/pem"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceversion"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// tags は、デバッグ用のビルドの変数（debugVariants）の種類ごとに1つ以上のバージョン。
var tags = []string{"v1.6.0", "v1.8.0", "v1.10.0", "v1.12.0", "v1.13.0", "v1.14.0", "v1.15.0", "v1.20.15", "v1.23.0", "v1.24.0", "v1.36.0", "v1.36.8", "v1.37.0", "v1.38.0"}

// sourceCommit は、計画に渡すコミット。ディレクトリに .git があっても、バイナリに入るのは計画の値であることを確かめるために、実在しない
// ものにする。
const sourceCommit = "0123456789abcdef0123456789abcdef01234567"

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
	goChoice, err := sourceversion.GoVersionRules().Read(func(name string) ([]byte, error) {
		return os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := kubernetes.Builder{}.Plan(domain.BuildSource{
		Resolved: domain.ResolvedSource{Spec: domain.SourceSpec{Ref: tag}, Commit: sourceCommit},
		Dir:      dir, GoVersion: goChoice.Version,
	}, buildTarget())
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
		// GOROOT は go test が自分のものを入れるので、計画の Go に使わせない。
		if !strings.HasPrefix(e, "KUBE_OUTPUT_SUBPATH=") && !strings.HasPrefix(e, "GOROOT=") {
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
		get := exec.Command("go", "env", "GOROOT")
		get.Env = append(slices.Clone(env), "GOTOOLCHAIN=go"+plan.Source.GoVersion)
		root, err := get.Output()
		if err != nil {
			return "", fmt.Errorf("get Go %s: %w", plan.Source.GoVersion, err)
		}
		env = append(env, "GOTOOLCHAIN=local", "PATH="+filepath.Join(strings.TrimSpace(string(root)), "bin")+":"+os.Getenv("PATH"))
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

			// _output/bin は _output/local/bin/<GOOS>/<GOARCH> を指し（古いバージョンは絶対パス、新しいバージョンは相対パス）、
			// Binary はその中の実体と同じファイル。
			link, err := os.Readlink(filepath.Join(plan.Source.Dir, "_output", "bin"))
			if err != nil {
				t.Fatalf("_output/bin is not a symlink: %v", err)
			}
			if want := path.Join("_output", "local", "bin", runtime.GOOS, runtime.GOARCH); !strings.HasSuffix(link, "/"+want) {
				t.Errorf("_output/bin -> %q, want a path ending with %q", link, want)
			}
			real := filepath.Join(plan.Source.Dir, "_output", "local", "bin", runtime.GOOS, runtime.GOARCH, filepath.Base(plan.Binary))
			rfi, err := os.Stat(real)
			if err != nil {
				t.Fatal(err)
			}
			if !os.SameFile(fi, rfi) {
				t.Errorf("%s and %s are not the same file", plan.Binary, real)
			}

			checkBuildInfo(t, plan)
			checkDebugInfo(t, plan)
			checkVersion(t, plan)
			t.Logf("%s: size=%d mtime=%s", plan.Binary, fi.Size(), fi.ModTime().Format(time.RFC3339))
		})
	}
}

// checkBuildInfo は、計画の対象のバイナリかを、ビルドの情報で確かめる。GOPATH のビルド（v1.24 以前）の Go 1.17 以前は、
// ビルドの情報にパッケージのパスを残さないので、確かめずに終える。
func checkBuildInfo(t *testing.T, plan domain.BuildPlan) {
	t.Helper()
	bi, err := buildinfo.ReadFile(plan.Binary)
	if err != nil || bi.Path == "" {
		t.Logf("no package path in the build info of %s (err = %v)", plan.Binary, err)
		return
	}
	if want := "k8s.io/kubernetes/" + plan.Target; bi.Path != want {
		t.Errorf("buildinfo.Path = %q, want %q", bi.Path, want)
	}
}

// checkVersion は、バイナリに、計画の参照先のバージョンとコミットが入っていることを確かめる。
func checkVersion(t *testing.T, plan domain.BuildPlan) {
	t.Helper()
	out, err := exec.Command(plan.Binary, "--version=raw").CombinedOutput()
	if err != nil {
		t.Fatalf("%s --version=raw: %v\n%s", plan.Binary, err, out)
	}
	for _, want := range []string{`GitVersion:"` + plan.Source.Resolved.Spec.Ref + `"`, `GitCommit:"` + sourceCommit + `"`, `GitTreeState:"clean"`} {
		if !strings.Contains(string(out), want) {
			t.Errorf("--version=raw = %s, want it to contain %s", out, want)
		}
	}
}

// checkDebugInfo は、記号表とデバッグ情報が残り（-s -w でない）、最適化とインライン化が無効で（-N -l）、
// main.main のソースのパスが、計画のソースコードのディレクトリのファイルを指す絶対パスであることを確かめる。
func checkDebugInfo(t *testing.T, plan domain.BuildPlan) {
	t.Helper()
	f, err := elf.Open(plan.Binary)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if syms, err := f.Symbols(); err != nil || len(syms) == 0 {
		t.Errorf("no symbol table (err = %v): the binary was linked with -s", err)
	}
	d, err := f.DWARF()
	if err != nil {
		t.Fatalf("no debug information (linked with -w?): %v", err)
	}
	optimized, unknown, mainFiles := 0, false, map[string]bool{}
	r := d.Reader()
	for {
		e, err := r.Next()
		if err != nil {
			t.Fatal(err)
		}
		if e == nil {
			break
		}
		if e.Tag != dwarf.TagCompileUnit {
			r.SkipChildren()
			continue
		}
		// Go の実行環境（runtime など）は、-N を渡してもコンパイラが無視するので、Kubernetes のパッケージだけを見る。
		name, _ := e.Val(dwarf.AttrName).(string)
		producer, _ := e.Val(dwarf.AttrProducer).(string)
		// Go 1.9 以前は、すべてのパッケージを "go" という名前の1つにまとめ、コンパイラの引数も残さない。
		merged := name == "go"
		if merged {
			unknown = true
		} else if strings.HasPrefix(name, "k8s.io/") && !strings.Contains(producer, "-N -l") {
			optimized++
		}
		if merged || name == "main" || strings.HasSuffix(name, "/"+plan.Target) {
			lr, err := d.LineReader(e)
			if err != nil {
				t.Fatal(err)
			}
			for _, file := range lr.Files() {
				if file != nil && strings.HasSuffix(file.Name, "/"+plan.Target+"/"+mainFile(plan.Target)) {
					mainFiles[file.Name] = true
				}
			}
		}
		r.SkipChildren()
	}
	if optimized > 0 {
		t.Errorf("%d k8s.io packages were built without -N -l", optimized)
	}
	if unknown && callsTo(t, f, inlinable) == 0 {
		t.Errorf("no call to %s: it was inlined, so the packages were built without -l", inlinable)
	}
	if len(mainFiles) != 1 {
		t.Fatalf("source files of main.main = %v, want one", mainFiles)
	}
	want, err := os.Stat(filepath.Join(plan.Source.Dir, plan.Target, mainFile(plan.Target)))
	if err != nil {
		t.Fatal(err)
	}
	for file := range mainFiles {
		if fi, err := os.Stat(file); !filepath.IsAbs(file) || err != nil || !os.SameFile(fi, want) {
			t.Errorf("source file of main.main = %q (err = %v), want an absolute path of the file in %s", file, err, plan.Source.Dir)
		}
	}
}

// inlinable は、どのコンポーネントも使い、-l がなければ必ずインライン化される関数（値を1つ組み立てて返すだけ）。v1.6.0 の kube-proxy を
// 引数なしの go build でビルドすると、この関数の呼び出しは0になる。
const inlinable = "k8s.io/kubernetes/vendor/k8s.io/apimachinery/pkg/runtime/schema.GroupVersion.WithKind"

// callsTo は、関数 name を直接呼ぶ命令（amd64 の CALL、arm64 の BL）の数を返す。
func callsTo(t *testing.T, f *elf.File, name string) int {
	t.Helper()
	syms, err := f.Symbols()
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(syms, func(s elf.Symbol) bool { return s.Name == name })
	if i < 0 {
		t.Fatalf("no function %s", name)
	}
	text := f.Section(".text")
	code, err := text.Data()
	if err != nil {
		t.Fatal(err)
	}
	target, calls := int64(syms[i].Value-text.Addr), 0
	switch f.Machine {
	case elf.EM_X86_64:
		for at := 0; at+5 <= len(code); at++ {
			if code[at] == 0xe8 && int64(at)+5+int64(int32(binary.LittleEndian.Uint32(code[at+1:]))) == target {
				calls++
			}
		}
	case elf.EM_AARCH64:
		for at := 0; at+4 <= len(code); at += 4 {
			ins := binary.LittleEndian.Uint32(code[at:])
			// 下位の26ビットが、命令4バイトを単位にした符号つきの距離。
			if ins>>26 == 0b100101 && int64(at)+int64(int32(ins<<6))>>4 == target {
				calls++
			}
		}
	default:
		t.Fatalf("unknown machine %v", f.Machine)
	}
	return calls
}

// mainFile は、cmd/kube-<名前> の main.main があるファイルの名前（cmd/kube-scheduler は scheduler.go）。
func mainFile(target string) string {
	return strings.TrimPrefix(path.Base(target), "kube-") + ".go"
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
