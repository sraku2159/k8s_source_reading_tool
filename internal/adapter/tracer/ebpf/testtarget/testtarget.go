// Package testtarget は、eBPF の Tracer のテスト（binfo、expr、uprobe、Tracer）が観測する小さなプログラム
// （testdata/target）をビルドする。テストだけが使う。
//
// テストを動かしている Go のほか、KAIDOKU_BINFO_GO_VERSIONS に挙げたバージョンでもビルドする。
// 例: KAIDOKU_BINFO_GO_VERSIONS=go1.24.13,go1.26.2 go test ./internal/adapter/tracer/ebpf/... ./internal/adapter/binfo/
// （Go のバージョンの自動取得を使うので、初回はネットワークが要る）。
package testtarget

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Build はビルドの組み合わせ。
type Build struct {
	Toolchain string // 空ならテストを動かしている Go
	Optimized bool   // false なら -gcflags=all=-N -l
}

func (b Build) String() string { return fmt.Sprintf("go=%s/optimized=%v", b.Toolchain, b.Optimized) }

var (
	mu    sync.Mutex
	built = map[Build]string{}
	dir   string
)

// Main はテストを動かし、ビルドしたバイナリを消して終わる。TestMain から呼ぶ。
func Main(m *testing.M) {
	code := m.Run()
	mu.Lock()
	if dir != "" {
		os.RemoveAll(dir)
	}
	mu.Unlock()
	os.Exit(code)
}

// Source は testdata/target のディレクトリ。
func Source() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "testdata", "target")
}

// Binary は、組み合わせ b でビルドしたバイナリのパスを返す。同じ組み合わせは1回だけビルドする。
func Binary(t testing.TB, b Build) string {
	t.Helper()
	mu.Lock()
	defer mu.Unlock()
	if p, ok := built[b]; ok {
		return p
	}
	if dir == "" {
		d, err := os.MkdirTemp("", "kaidoku-ebpf-target-")
		if err != nil {
			t.Fatal(err)
		}
		dir = d
	}
	out := filepath.Join(dir, fmt.Sprintf("target-%s-%v", b.Toolchain, b.Optimized))
	args := []string{"build", "-o", out}
	if !b.Optimized {
		args = append(args, "-gcflags=all=-N -l")
	}
	cmd := exec.Command("go", append(args, ".")...)
	cmd.Dir = Source()
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=", "CGO_ENABLED=0")
	if b.Toolchain != "" {
		cmd.Env = append(cmd.Env, "GOTOOLCHAIN="+b.Toolchain)
	}
	if o, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build target (%v): %v\n%s", b, err, o)
	}
	built[b] = out
	return out
}

// OldGo は、testdata/oldgo を、Go のバージョン toolchain（空ならテストを動かしている Go）と CPU の種類 arch の -N -l でビルドした
// バイナリのパスを返す。古い Go でもビルドできる書き方だけのプログラムで、標準入力の1行ごとに main.sync を1回呼ぶ。
func OldGo(t testing.TB, toolchain, arch string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "oldgo")
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("go", args...)
		cmd.Dir = oldGoSource()
		cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=", "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+arch)
		if toolchain != "" {
			cmd.Env = append(cmd.Env, "GOTOOLCHAIN="+toolchain)
		}
		if o, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go %q with %q for %s: %v\n%s", args, toolchain, arch, err, o)
		}
	}
	if toolchain == "" || domain.CompareGoVersions(strings.TrimPrefix(toolchain, "go"), "1.10") >= 0 {
		run("build", "-gcflags=all=-N -l", "-o", out, ".")
		return out
	}
	// Go 1.9 以前は all= を付けられず、-gcflags が標準ライブラリにも効く。arm64 の runtime は -N -l ではリンクできないので、
	// 先に標準ライブラリをふつうにビルドしておき、それを使う。
	pkgs := filepath.Join(t.TempDir(), "pkg")
	run("install", "-pkgdir="+pkgs, "std")
	run("build", "-pkgdir="+pkgs, "-gcflags=-N -l", "-o", out, ".")
	return out
}

func oldGoSource() string { return filepath.Join(filepath.Dir(Source()), "oldgo") }

// OldGoLine は testdata/oldgo/main.go の「probe:oldgo」の行（引数、戻り値、ローカル変数に値が入ったあとの行）。
func OldGoLine(t testing.TB) int {
	t.Helper()
	return lineOf(t, oldGoSource(), "// probe:oldgo")
}

// OldGoDeclareLine は testdata/oldgo/main.go の「probe:declare」の行（ローカル変数 doubled を宣言する行）。
func OldGoDeclareLine(t testing.TB) int {
	t.Helper()
	return lineOf(t, oldGoSource(), "// probe:declare")
}

// OldGoCapturedLine は testdata/oldgo/main.go の「probe:captured」の行（関数リテラルの中で、外から受け取った err に代入した次の行）。
func OldGoCapturedLine(t testing.TB) int {
	t.Helper()
	return lineOf(t, oldGoSource(), "// probe:captured")
}

// OldGoShadowedLine は testdata/oldgo/main.go の「probe:shadowed」の行（同じ名前の変数のうち、外側の reply を読む行）。
func OldGoShadowedLine(t testing.TB) int {
	t.Helper()
	return lineOf(t, oldGoSource(), "// probe:shadowed")
}

// Toolchains は、テストを動かしている Go（空の文字列）と、KAIDOKU_BINFO_GO_VERSIONS に挙げたバージョン。
func Toolchains() []string {
	out := []string{""}
	for _, v := range strings.Split(os.Getenv("KAIDOKU_BINFO_GO_VERSIONS"), ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// Builds は、Toolchains のそれぞれの、-N -l と最適化したビルド。
func Builds() []Build {
	var out []Build
	for _, tc := range Toolchains() {
		out = append(out, Build{Toolchain: tc}, Build{Toolchain: tc, Optimized: true})
	}
	return out
}

// MarkerLine は testdata/target/main.go の「probe:line」の行（handle の2つめの文。-N -l のビルドだけに機械語がある）。
func MarkerLine(t testing.TB) int { return Line(t, "// probe:line") }

// FirstLine は testdata/target/main.go の「probe:first」の行（handle の最初の文。最適化したビルドにも機械語がある）。
func FirstLine(t testing.TB) int { return Line(t, "// probe:first") }

// Line は testdata/target/main.go で marker を含む最初の行の番号。
func Line(t testing.TB, marker string) int {
	t.Helper()
	return lineOf(t, Source(), marker)
}

// lineOf は、ディレクトリ dir の main.go で marker を含む最初の行の番号。
func lineOf(t testing.TB, dir, marker string) int {
	t.Helper()
	f, err := os.Open(filepath.Join(dir, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		if strings.Contains(sc.Text(), marker) {
			return n
		}
	}
	t.Fatalf("no %q marker", marker)
	return 0
}
