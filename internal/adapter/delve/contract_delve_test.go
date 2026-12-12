//go:build delve_v1_26 || delve_v1_27

// 本物の Delve で動かす契約テスト。通常の go test では動かさない。Delve の版ごとに build tag を1つ選んで動かす
// （docs/decisions/0005 の「決めたこと」の3）。対象は testdata/target を、版の表で選ばれる Go でビルドする。
//
//	GOTOOLCHAIN=go1.27.4 go install github.com/go-delve/delve/cmd/dlv@v1.27.2
//	KAIDOKU_DLV=$(go env GOPATH)/bin/dlv go test -tags delve_v1_27 -count=1 -v ./internal/adapter/delve/
//
//	GOBIN=/tmp/dlv126 go install github.com/go-delve/delve/cmd/dlv@v1.26.3
//	KAIDOKU_DLV=/tmp/dlv126/dlv go test -tags delve_v1_26 -count=1 -v ./internal/adapter/delve/
//
// KAIDOKU_DLV を省くと PATH の dlv を使う。テストは dlv の版が build tag の版と同じかを確かめる。
// Go の版の自動取得（GOTOOLCHAIN）で対象のビルドに使う Go を取るので、初回はネットワークが要る。
// ptrace で取り付けるので、Linux では ptrace が許されている必要がある（/proc/sys/kernel/yama/ptrace_scope が 0、
// または dlv を同じユーザーの root で動かす）。
package delve_test

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const probeFunction = "main.handle"

var (
	buildOnce sync.Once
	builtPath string
	buildErr  error
)

// targetBinary は testdata/target を testGoToolchain でビルドしたバイナリを返す。
func targetBinary(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "kaidoku-delve-target-")
		if err != nil {
			buildErr = err
			return
		}
		builtPath = filepath.Join(dir, "target")
		src, _ := filepath.Abs("testdata/target")
		cmd := exec.Command("go", "build", "-gcflags=all=-N -l", "-o", builtPath, ".")
		cmd.Dir = src
		cmd.Env = append(os.Environ(), "GOTOOLCHAIN="+testGoToolchain, "GOWORK=off", "GOFLAGS=")
		if out, err := cmd.CombinedOutput(); err != nil {
			buildErr = fmt.Errorf("build target with %s: %v\n%s", testGoToolchain, err, out)
		}
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return builtPath
}

// dlvPath は、KAIDOKU_DLV か PATH の dlv を返し、版が testDelveVersion かを確かめる。
func dlvPath(t *testing.T) string {
	t.Helper()
	path := os.Getenv("KAIDOKU_DLV")
	if path == "" {
		var err error
		if path, err = exec.LookPath("dlv"); err != nil {
			t.Fatalf("dlv is not found: set KAIDOKU_DLV (%v)", err)
		}
	}
	out, err := exec.Command(path, "version").CombinedOutput()
	if err != nil {
		t.Fatalf("%s version: %v\n%s", path, err, out)
	}
	if want := "Version: " + strings.TrimPrefix(testDelveVersion, "v"); !strings.Contains(string(out), want) {
		t.Fatalf("%s is not Delve %s:\n%s", path, testDelveVersion, out)
	}
	return path
}

// target は、標準入力の1行ごとに handle を1回呼ぶプロセス。
type target struct {
	process domain.Process
	stdin   io.WriteCloser
	lines   chan string
}

func startTarget(t *testing.T) *target {
	t.Helper()
	bin := targetBinary(t)
	cmd := exec.Command(bin)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	tg := &target{
		process: domain.Process{Component: "target", PID: cmd.Process.Pid, BinaryPath: bin},
		stdin:   stdin,
		lines:   make(chan string, 1024),
	}
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			tg.lines <- sc.Text()
		}
		close(tg.lines)
	}()
	return tg
}

// send は name を1行送り、handle が返した結果の行を待つ。対象が止まったままなら失敗する。
func (tg *target) send(t *testing.T, name string) string {
	t.Helper()
	if _, err := fmt.Fprintln(tg.stdin, name); err != nil {
		t.Fatalf("write to target: %v", err)
	}
	select {
	case line, ok := <-tg.lines:
		if !ok {
			t.Fatal("target exited")
		}
		return line
	case <-time.After(contract.WaitTimeout):
		t.Fatalf("target did not answer %q (is it stopped?)", name)
		return ""
	}
}

type launches struct {
	mu       sync.Mutex
	versions []string
}

func newTracer(t *testing.T, socketParent string, l *launches) *delve.Tracer {
	return newTracerBuffer(t, socketParent, l, 0)
}

func newTracerBuffer(t *testing.T, socketParent string, l *launches, buffer int) *delve.Tracer {
	dlv := dlvPath(t)
	return delve.NewTracer(delve.Config{
		Launcher: func(version string) []string {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.versions = append(l.versions, version)
			return []string{dlv}
		},
		SocketParent: socketParent,
		StartTimeout: time.Minute,
		EventBuffer:  buffer,
	})
}

func probe() domain.Probe {
	return domain.Probe{
		ID: "handle", Component: "target", Function: probeFunction, Detail: domain.DetailStep,
		Extract: []domain.Extraction{{Name: "name", Expr: "r.Name"}},
	}
}

func TestContract(t *testing.T) {
	contract.RunTracer(t, func(t *testing.T) contract.TracerFixture {
		tg := startTarget(t)
		const buffer = 4
		return contract.TracerFixture{
			Tracer:  newTracerBuffer(t, t.TempDir(), &launches{}, buffer),
			Target:  tg.process,
			Probe:   probe(),
			Trigger: func(t *testing.T) { tg.send(t, "web") },
			Missing: domain.Process{Component: "target", PID: math.MaxInt32},
			Overflow: func(t *testing.T) int {
				const n = buffer + 6
				for range n {
					tg.send(t, "web")
				}
				return n
			},
		}
	})
}

// 契約に加えて、Delve の版の選び方、イベントの中身、取り外したあとも対象が動き続けること、
// ソケットのディレクトリの権限と片付けを確かめる。
func TestDelveSession(t *testing.T) {
	tg := startTarget(t)
	parent := t.TempDir()
	l := &launches{}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	s, err := newTracer(t, parent, l).Attach(ctx, tg.process)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(l.versions, []string{testDelveVersion}) {
		t.Errorf("launched Delve versions = %v, want [%s]", l.versions, testDelveVersion)
	}
	dirs, _ := filepath.Glob(filepath.Join(parent, "*"))
	if len(dirs) != 1 {
		t.Fatalf("socket directories = %v, want one", dirs)
	}
	if fi, err := os.Stat(dirs[0]); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("socket directory mode = %v, %v; want 0700", fi.Mode().Perm(), err)
	}

	full := probe()
	full.Detail = domain.DetailFull
	if err := s.SetProbes(ctx, []domain.Probe{full}); err != nil {
		t.Fatal(err)
	}
	if got := tg.send(t, "web-1"); got != "handled web-1 6" {
		t.Errorf("target answered %q while traced", got)
	}
	var e domain.Event
	select {
	case e = <-s.Events():
	case <-time.After(contract.WaitTimeout):
		t.Fatal("no event")
	}
	if e.Extracted["name"] != "web-1" {
		t.Errorf("Extracted[name] = %q, want web-1", e.Extracted["name"])
	}
	// このリポジトリの中なので、パスはリポジトリのルート（.git のあるディレクトリ）からの相対パスになる。
	if len(e.Stack) < 2 || e.Stack[0].File != "internal/adapter/delve/testdata/target/main.go" || e.Stack[0].Line == 0 ||
		e.Stack[1].Function != "main.main" {
		t.Errorf("stack must start with handle in the repository-relative main.go, then main.main, got %+v", e.Stack)
	}
	if e.Goroutine == 0 {
		t.Error("Goroutine is 0")
	}
	if len(e.Values) < 2 || !hasValue(e.Values[0].Args, "r") || !hasValue(e.Values[1].Locals, "r") {
		t.Errorf("DetailFull must load r in handle and main.main, got %+v", e.Values)
	}
	r := findValue(e.Values[0].Args, "r")
	if r == nil || !strings.Contains(r.Text, "web-1") {
		t.Errorf("argument r = %+v, want the request with web-1", r)
	}

	if err := s.Detach(ctx); err != nil {
		t.Fatal(err)
	}
	if got := tg.send(t, "after-detach"); got != "handled after-detach 6" {
		t.Errorf("target answered %q after Detach", got)
	}
	if rest, _ := filepath.Glob(filepath.Join(parent, "*")); len(rest) != 0 {
		t.Errorf("socket directory is left after Detach: %v", rest)
	}
}

// 取り付けている最中に対象が終わると Events が閉じ、SetProbes は失敗し、Detach は片付けだけをして成功する。
func TestDelveTargetExits(t *testing.T) {
	tg := startTarget(t)
	parent := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	s, err := newTracer(t, parent, &launches{}).Attach(ctx, tg.process)
	if err != nil {
		t.Fatal(err)
	}
	_ = tg.stdin.Close() // 対象は標準入力の終わりで終わる
	select {
	case _, ok := <-s.Events():
		if ok {
			t.Fatal("unexpected event")
		}
	case <-time.After(contract.WaitTimeout):
		t.Fatal("Events was not closed after the target exited")
	}
	if err := s.SetProbes(ctx, []domain.Probe{probe()}); err == nil {
		t.Error("SetProbes succeeded after the target exited")
	}
	if err := s.Detach(ctx); err != nil {
		t.Errorf("Detach after the target exited: %v", err)
	}
	if rest, _ := filepath.Glob(filepath.Join(parent, "*")); len(rest) != 0 {
		t.Errorf("socket directory is left: %v", rest)
	}
}

// 要件の「追跡を有効にした状態と無効にした状態で、同じデータを送信する」の手元の目安。同じ入力で結果が同じことを
// 確かめ、所要時間を記録する（閾値はフェーズ1の計測で決めるので、ここでは判定しない）。
func TestDelveSameResultWithAndWithoutTracing(t *testing.T) {
	const n = 200
	tg := startTarget(t)
	run := func() ([]string, time.Duration) {
		start := time.Now()
		var out []string
		for i := range n {
			out = append(out, tg.send(t, fmt.Sprintf("obj-%d", i)))
		}
		return out, time.Since(start)
	}
	plain, plainTime := run()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	s, err := newTracer(t, t.TempDir(), &launches{}).Attach(ctx, tg.process)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Detach(ctx) }()
	if err := s.SetProbes(ctx, []domain.Probe{probe()}); err != nil {
		t.Fatal(err)
	}
	traced, tracedTime := run()
	if !slices.Equal(plain, traced) {
		t.Error("results differ with tracing")
	}
	count := 0
	for range n {
		select {
		case <-s.Events():
			count++
		case <-time.After(contract.WaitTimeout):
		}
	}
	if count != n {
		t.Errorf("received %d events for %d calls", count, n)
	}
	t.Logf("%d calls: %v without tracing, %v with tracing (%.0f µs per traced call)",
		n, plainTime, tracedTime, float64((tracedTime-plainTime).Microseconds())/n)
}

func hasValue(vs []domain.Value, name string) bool { return findValue(vs, name) != nil }

func findValue(vs []domain.Value, name string) *domain.Value {
	for i := range vs {
		if vs[i].Name == name {
			return &vs[i]
		}
	}
	return nil
}
