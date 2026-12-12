// Package testtarget は、eBPF の Tracer のテスト（binfo、expr、uprobe、Tracer）が観測する小さなプログラム
// （testdata/target）をビルドする。テストだけが使う。
//
// テストを動かしている Go のほか、KAIDOKU_BINFO_GO_VERSIONS に挙げた版でもビルドする。
// 例: KAIDOKU_BINFO_GO_VERSIONS=go1.24.13,go1.26.2 go test ./internal/adapter/tracer/ebpf/...
// （Go の版の自動取得を使うので、初回はネットワークが要る）。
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

// Toolchains は、テストを動かしている Go（空の文字列）と、KAIDOKU_BINFO_GO_VERSIONS に挙げた版。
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
	f, err := os.Open(filepath.Join(Source(), "main.go"))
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
