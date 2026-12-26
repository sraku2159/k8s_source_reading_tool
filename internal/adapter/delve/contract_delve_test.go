//go:build delve_v1_26 || delve_v1_27 || delve_old

// 本物の Delve で動かす契約テスト。通常の go test では動かさない。Delve のバージョンごとに build tag を1つ選んで動かす
// （docs/decisions/0005 の「決めたこと」の3）。対象は testdata/target を、バージョンの表で選ばれる Go でビルドする。
//
//	GOTOOLCHAIN=go1.27.4 go install github.com/go-delve/delve/cmd/dlv@v1.27.2
//	KAIDOKU_DLV=$(go env GOPATH)/bin/dlv go test -tags delve_v1_27 -count=1 -v ./internal/adapter/delve/
//
//	GOBIN=/tmp/dlv126 go install github.com/go-delve/delve/cmd/dlv@v1.26.3
//	KAIDOKU_DLV=/tmp/dlv126/dlv go test -tags delve_v1_26 -count=1 -v ./internal/adapter/delve/
//
// それより古い Delve は contract-old.sh でまとめて動かす。
//
// KAIDOKU_DLV を省くと PATH の dlv を使う。テストは dlv のバージョンが build tag のバージョンと同じかを確かめる。
// Go のバージョンの自動取得（GOTOOLCHAIN）で対象のビルドに使う Go を取るので、初回はネットワークが要る。
// ptrace でアタッチするので、Linux では ptrace が許されている必要がある（/proc/sys/kernel/yama/ptrace_scope が 0、
// または dlv を同じユーザーの root で動かす）。
package delve_test

import (
	"bufio"
	"context"
	"errors"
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
		minor, err := delve.GoMinor(testGoToolchain)
		if err != nil {
			buildErr = err
			return
		}
		if minor < 11 { // モジュールは Go 1.11 から
			buildErr = buildInGOPATH(filepath.Join(dir, "gopath"), src, builtPath)
			return
		}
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

// buildInGOPATH は、dir のコマンドを、GOPATH を gopath にして testGoToolchain でビルドし、out に置く。
func buildInGOPATH(gopath, dir, out string) error {
	goroot, err := targetGoRoot()
	if err != nil {
		return err
	}
	flags := "all=-N -l"
	if minor, err := delve.GoMinor(testGoToolchain); err != nil {
		return err
	} else if minor < 10 { // all= は Go 1.10 から（https://go.dev/doc/go1.10#build）
		flags = "-N -l"
	}
	cmd := exec.Command(filepath.Join(goroot, "bin", "go"), "build", "-gcflags="+flags, "-o", out, ".")
	cmd.Dir = dir
	// mise は GOROOT を環境変数に入れるので、使う go コマンドに合わせる。
	cmd.Env = append(os.Environ(), "GOROOT="+goroot, "GO111MODULE=off", "GOWORK=off", "GOFLAGS=", "GOPATH="+gopath)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("build with %s: %v\n%s", testGoToolchain, err, out)
	}
	return nil
}

// targetGoRoot は、testGoToolchain の GOROOT を返す。GO111MODULE=off では GOTOOLCHAIN による切り替えが効かないので、
// この GOROOT の go コマンドそのものを使う。
func targetGoRoot() (string, error) {
	cmd := exec.Command("go", "env", "GOROOT")
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN="+testGoToolchain)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("find %s: %w", testGoToolchain, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// dlvPath は、KAIDOKU_DLV か PATH の dlv を返し、バージョンが testDelveVersion かを確かめる。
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

// targetFile は testdata/target/main.go のリポジトリからの相対パス。
const targetFile = "internal/adapter/delve/testdata/target/main.go"

// lineMarker は、testdata/target/main.go の handle の中で、行の観測を置く行に付けた目印。
const lineMarker = "// probe:line"

// markedLine は、testdata/target/main.go で marker を含む最初の行の番号を返す。
func markedLine(t *testing.T, marker string) int {
	t.Helper()
	data, err := os.ReadFile("testdata/target/main.go")
	if err != nil {
		t.Fatal(err)
	}
	for i, l := range strings.Split(string(data), "\n") {
		if strings.Contains(l, marker) {
			return i + 1
		}
	}
	t.Fatalf("testdata/target/main.go has no line with %q", marker)
	return 0
}

// lineProbe は、handle の中の1回だけ通る行（lineMarker の行）を観測する。
func lineProbe(t *testing.T) domain.Probe {
	return domain.Probe{
		ID: "handle-line", Component: "target", Function: probeFunction, Detail: domain.DetailStep,
		File: targetFile, Line: markedLine(t, lineMarker),
		Extract: []domain.Extraction{{Name: "doubled", Expr: "doubled"}},
	}
}

// returnProbe は handle の戻りを観測し、名前のある戻り値 total を読む。
func returnProbe() domain.Probe {
	return domain.Probe{
		ID: "handle-return", Component: "target", Function: probeFunction, Detail: domain.DetailStep, Return: true,
		Extract: []domain.Extraction{{Name: "total", Expr: "total"}},
	}
}

func TestContract(t *testing.T) {
	contract.RunTracer(t, func(t *testing.T) contract.TracerFixture {
		tg := startTarget(t)
		const buffer = 4
		line, ret := lineProbe(t), returnProbe()
		return contract.TracerFixture{
			Tracer:      newTracerBuffer(t, t.TempDir(), &launches{}, buffer),
			Target:      tg.process,
			Probe:       probe(),
			LineProbe:   &line,
			ReturnProbe: &ret,
			Trigger:     func(t *testing.T) { tg.send(t, "web") },
			Missing:     domain.Process{Component: "target", PID: math.MaxInt32},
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

// 契約に加えて、Delve のバージョンの選び方、イベントの中身、取り外したあとも対象が動き続けること、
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
	if err := contract.SetProbes(ctx, s, []domain.Probe{full}); err != nil {
		t.Fatal(err)
	}
	if got := tg.send(t, "web-1"); got != "handled web-1 6" {
		t.Errorf("target answered %q while traced", got)
	}
	var e domain.Event
	select {
	case te := <-s.Events():
		if te.Event == nil {
			t.Fatalf("got %+v, want an event", te)
		}
		e = *te.Event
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

// returnValuesUnreadable は、戻る命令で止まったときに、この Delve が引数と戻り値を読めないかを表す。v1.7.3 と、
// Go 1.14 の対象での v1.5.0 は、戻る命令のアドレスの行が分からず、変数がまだ宣言されていないとみなす。Tracer の戻りの観測だけに関わり、ブレークポイントとコアダンプには
// 関わらない（止めずに記録するのは eBPF）。
var returnValuesUnreadable = testDelveVersion == "v1.7.3" || strings.HasPrefix(testGoToolchain, "go1.14.")

// 行と戻りの観測の中身（行で見えるローカル変数、名前のある戻り値）と、置けない位置をエラーにすること。
// エラーのあとも、観測する箇所を置き直せば観測を続けられる。
func TestDelveLineAndReturn(t *testing.T) {
	tg := startTarget(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	s, err := newTracer(t, t.TempDir(), &launches{}).Attach(ctx, tg.process)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Detach(ctx) }()

	line, ret := lineProbe(t), returnProbe()
	if err := contract.SetProbes(ctx, s, []domain.Probe{line, ret}); err != nil {
		t.Fatal(err)
	}
	if got := tg.send(t, "web-1"); got != "handled web-1 6" {
		t.Errorf("target answered %q while traced", got)
	}
	le := receiveEvent(t, s.Events())
	if le.Probe != line.ID || le.Extracted["doubled"] != "6" || le.Stack[0].Line != line.Line {
		t.Errorf("line event = %s at line %d with %v, want %s at line %d with doubled 6", le.Probe, le.Stack[0].Line, le.Extracted, line.ID, line.Line)
	}
	re := receiveEvent(t, s.Events())
	if re.Probe != ret.ID || re.Stack[0].Function != probeFunction {
		t.Errorf("return event = %s in %s, want %s in %s", re.Probe, re.Stack[0].Function, ret.ID, probeFunction)
	}
	if !returnValuesUnreadable {
		if re.Extracted["total"] != "6" {
			t.Errorf("return event has %v, want total 6", re.Extracted)
		}
		if v := findValue(re.Values[0].Args, "total"); v == nil || v.Text != "6" {
			t.Errorf("return event must carry the named result total = 6 in the arguments, got %+v", re.Values[0].Args)
		}
	}

	// リポジトリのルートの外のパスに置いたとき（ほかのモジュールのファイル）を、末尾で決まるパスで代わりに確かめる。
	suffix := line
	suffix.File = "testdata/target/main.go"
	if err := contract.SetProbes(ctx, s, []domain.Probe{suffix}); err != nil {
		t.Fatalf("SetProbes with a path that only its suffix matches: %v", err)
	}
	tg.send(t, "web-2")
	if e := receiveEvent(t, s.Events()); e.Stack[0].File != suffix.File || e.Stack[0].Line != suffix.Line {
		t.Errorf("line event by suffix at %s:%d, want %s:%d", e.Stack[0].File, e.Stack[0].Line, suffix.File, suffix.Line)
	}

	invalid := map[string]func(p *domain.Probe){
		"file not in the binary": func(p *domain.Probe) { p.File = "nope/main.go" },
		"line without a statement": func(p *domain.Probe) {
			p.Line = markedLine(t, "// handle は名前のある戻り値")
		},
		"line in another function": func(p *domain.Probe) { p.Line = markedLine(t, "fmt.Println") },
		"return of a missing function": func(p *domain.Probe) {
			p.File, p.Line, p.Return, p.Function = "", 0, true, "main.nope"
		},
		"entry of a missing function": func(p *domain.Probe) { p.File, p.Line, p.Function = "", 0, "main.nope" },
	}
	for name, mutate := range invalid {
		p := line
		mutate(&p)
		if err := contract.SetProbes(ctx, s, []domain.Probe{p}); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("SetProbes with %s = %v, want ErrInvalidArgument", name, err)
		}
	}
	if err := contract.SetProbes(ctx, s, []domain.Probe{line}); err != nil {
		t.Fatal(err)
	}
	tg.send(t, "web-3")
	if e := receiveEvent(t, s.Events()); e.Probe != line.ID {
		t.Errorf("event after the errors is for %q, want %q", e.Probe, line.ID)
	}
	expectNoEvent(t, s.Events())
}

func receiveEvent(t *testing.T, events <-chan domain.TracerEvent) domain.Event {
	t.Helper()
	select {
	case te, ok := <-events:
		if !ok {
			t.Fatal("Events was closed")
		}
		if te.Event == nil {
			t.Fatalf("got %+v, want an event", te)
		}
		e := *te.Event
		if len(e.Stack) == 0 || len(e.Values) == 0 {
			t.Fatalf("event %q has no stack or values: %+v", e.Probe, e)
		}
		return e
	case <-time.After(contract.WaitTimeout):
		t.Fatal("no event")
		return domain.Event{}
	}
}

func expectNoEvent(t *testing.T, events <-chan domain.TracerEvent) {
	t.Helper()
	select {
	case e := <-events:
		t.Errorf("unexpected event %+v", e)
	case <-time.After(200 * time.Millisecond):
	}
}

// アタッチしている最中に対象が終わると Events が閉じ、SetProbes は失敗し、Detach は片付けだけをして成功する。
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
	if err := contract.SetProbes(ctx, s, []domain.Probe{probe()}); err == nil {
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
	if err := contract.SetProbes(ctx, s, []domain.Probe{probe()}); err != nil {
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
