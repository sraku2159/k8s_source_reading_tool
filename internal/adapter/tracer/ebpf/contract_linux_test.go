//go:build linux

// eBPF の Tracer の契約テスト。root か、eBPF を読み込めるケーパビリティが要る。読み込めない環境（CI など）では
// 飛ばす。対象は testtarget のプログラムで、テストを動かしている Go と KAIDOKU_BINFO_GO_VERSIONS のバージョンの、
// -N -l と最適化したビルドのそれぞれで確かめる。
//
//	sudo -E env "PATH=$PATH" KAIDOKU_BINFO_GO_VERSIONS=go1.24.13,go1.26.2 go test -count=1 -v ./internal/adapter/tracer/ebpf/
package ebpf_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/cilium/ebpf"
	"golang.org/x/sys/unix"

	tracer "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/testtarget"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/uprobe"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestMain(m *testing.M) { testtarget.Main(m) }

const (
	probeFunction = "main.handle"
	// targetFile は testtarget/testdata/target/main.go のリポジトリからの相対パス。
	targetFile = "internal/adapter/tracer/ebpf/testtarget/testdata/target/main.go"
)

// requireEBPF は、eBPF を読み込めない環境ではテストを飛ばす。検証器が断ったときは失敗にする。
func requireEBPF(t *testing.T) {
	t.Helper()
	o, err := uprobe.Load()
	var verr *ebpf.VerifierError
	if errors.As(err, &verr) {
		t.Fatalf("the verifier rejected the program: %+v", verr)
	}
	if errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES) {
		t.Skipf("eBPF needs root or CAP_BPF and CAP_PERFMON: %v", err)
	}
	if err != nil {
		t.Fatalf("%+v", err)
	}
	o.Close()
}

// target は、標準入力の1行ごとに handle を1回呼ぶプロセス。
type target struct {
	process domain.Process
	stdin   io.WriteCloser
	lines   chan string
}

func startTarget(t *testing.T, b testtarget.Build) *target {
	t.Helper()
	return startBinary(t, testtarget.Binary(t, b))
}

// startBinary は、標準入力の1行ごとに1行答えるプログラム bin を、対象として起動する。
func startBinary(t *testing.T, bin string) *target {
	t.Helper()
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

// send は name を1行送り、handle が返した結果の行を待つ。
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
		t.Fatalf("target did not answer %q", name)
		return ""
	}
}

func probe() domain.Probe {
	return domain.Probe{
		ID: "handle", Component: "target", Function: probeFunction, Detail: domain.DetailStep,
		Extract: []domain.Extraction{{Name: "name", Expr: "r.Name"}},
	}
}

// lineProbe は handle の中の1回だけ通る行を観測する。最適化したビルドでは2つめの文に機械語がないので、
// 最初の文にする。
func lineProbe(t *testing.T, b testtarget.Build) domain.Probe {
	p := domain.Probe{
		ID: "handle-line", Component: "target", Function: probeFunction, Detail: domain.DetailStep,
		File: targetFile, Line: testtarget.MarkerLine(t),
		Extract: []domain.Extraction{{Name: "doubled", Expr: "doubled"}},
	}
	if b.Optimized {
		p.Line = testtarget.FirstLine(t)
		p.Extract = []domain.Extraction{{Name: "replicas", Expr: "r.Replicas"}}
	}
	return p
}

// inlinedProbe は label の入口を観測する。最適化したビルドでは label が handle に埋め込まれる。
func inlinedProbe() domain.Probe {
	return domain.Probe{ID: "label", Component: "target", Function: "main.label", Detail: domain.DetailStep}
}

func returnProbe() domain.Probe {
	return domain.Probe{
		ID: "handle-return", Component: "target", Function: probeFunction, Detail: domain.DetailStep, Return: true,
		Extract: []domain.Extraction{{Name: "total", Expr: "total"}},
	}
}

func TestContract(t *testing.T) {
	requireEBPF(t)
	for _, b := range testtarget.Builds() {
		t.Run(b.String(), func(t *testing.T) {
			contract.RunTracer(t, func(t *testing.T) contract.TracerFixture {
				tg := startTarget(t, b)
				const buffer = 4
				line, ret, inl := lineProbe(t, b), returnProbe(), inlinedProbe()
				return contract.TracerFixture{
					Tracer:      tracer.NewTracer(tracer.Config{EventBuffer: buffer}),
					Target:      tg.process,
					Probe:       probe(),
					LineProbe:   &line,
					ReturnProbe: &ret,
					// -N -l のビルドでは label は埋め込まれず、本体の入口で観測する。どちらのビルドでも同じ確かめが通る
					// （CI の eBPF のジョブは skip を落とすので、ビルドで分けない）。
					InlinedProbe: &inl,
					Trigger:      func(t *testing.T) { tg.send(t, "web") },
					Missing:      domain.Process{Component: "target", PID: math.MaxInt32},
					Overflow: func(t *testing.T) int {
						const n = buffer + 6
						for range n {
							tg.send(t, "web")
						}
						// 記録は ring buffer を見に行く間隔だけ遅れて届くので、読み手がイベントにし終えるまで待つ
						// （待たないと、契約テストが読み始めるのと競い、溢れないことがある）。
						time.Sleep(200 * time.Millisecond)
						return n
					},
				}
			})
		})
	}
}

// 契約に加えて、イベントの中身（取り出した値、相対パスのスタック、goroutine）、取り外したあとも対象が動き続けること、
// 付け方（PMU と tracefs）の両方で同じに動くことを確かめる。
func TestSession(t *testing.T) {
	requireEBPF(t)
	for _, b := range testtarget.Builds() {
		for _, how := range []uprobe.Method{uprobe.PMU, uprobe.Tracefs} {
			name := b.String() + "/pmu"
			if how == uprobe.Tracefs {
				name = b.String() + "/tracefs"
			}
			t.Run(name, func(t *testing.T) { session(t, b, how) })
		}
	}
}

func session(t *testing.T, b testtarget.Build, how uprobe.Method) {
	tg := startTarget(t, b)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	s, err := tracer.NewTracer(tracer.Config{Method: how}).Attach(ctx, tg.process)
	if err != nil {
		t.Fatal(err)
	}
	ret := returnProbe()
	ret.Extract = append(ret.Extract, domain.Extraction{Name: "replicas", Expr: "r.Replicas"})
	if err := contract.SetProbes(ctx, s, []domain.Probe{probe(), lineProbe(t, b), ret}); err != nil {
		t.Fatal(err)
	}
	if got := tg.send(t, "web-1"); got != "handled web-1 13" {
		t.Errorf("target answered %q while traced", got)
	}
	var events []domain.Event
	for range 3 {
		select {
		case te := <-s.Events():
			e := eventOf(t, te)
			events = append(events, e)
		case <-time.After(contract.WaitTimeout):
			t.Fatalf("got %d events, want 3", len(events))
		}
	}
	entry, line, exit := events[0], events[1], events[2]
	if entry.Extracted["name"] != "web-1" {
		t.Errorf("entry Extracted[name] = %q, want web-1", entry.Extracted["name"])
	}
	if got, want := line.Extracted["doubled"]+line.Extracted["replicas"], map[bool]string{false: "6", true: "3"}[b.Optimized]; got != want {
		t.Errorf("line Extracted = %v, want %s", line.Extracted, want)
	}
	if exit.Extracted["replicas"] != "3" {
		t.Errorf("return Extracted[replicas] = %q, want 3", exit.Extracted["replicas"])
	}
	// 最適化したビルドでは、戻るアドレスで名前のある戻り値に場所がなく、読めない値（空）になる。
	if want := "13"; !b.Optimized && exit.Extracted["total"] != want {
		t.Errorf("return Extracted[total] = %q, want %s", exit.Extracted["total"], want)
	}
	// 入口と戻りでは戻りアドレスを足すが、カーネルが足したときに同じフレームが2つ並ばない。
	for _, e := range events {
		if len(e.Stack) < 3 || e.Stack[2].Function != "runtime.main" {
			t.Errorf("event %q: stack must be handle, main.main, runtime.main, got %+v", e.Probe, e.Stack)
		}
	}
	for _, e := range events {
		// このリポジトリの中なので、パスはリポジトリのルートからの相対パスになる。
		if len(e.Stack) < 2 || e.Stack[1].Function != "main.main" || !strings.HasPrefix(e.Stack[1].File, "internal/adapter/tracer/ebpf/testtarget/") {
			t.Errorf("event %q: stack must have main.main in the repository-relative main.go below handle, got %+v", e.Probe, e.Stack)
		}
		if e.Goroutine == 0 || e.Goroutine != entry.Goroutine {
			t.Errorf("event %q: goroutine %d, want the entry's %d (not 0)", e.Probe, e.Goroutine, entry.Goroutine)
		}
		if d := time.Since(e.Time); d < 0 || d > time.Minute {
			t.Errorf("event %q: Time %v is not around now", e.Probe, e.Time)
		}
	}

	// 観測した関数のフレームの値（0009 の案A）。変数そのものと、ポインタの先を読む。
	if r, ok := value(entry, "r"); !ok || !strings.HasPrefix(r.Text, "*main.request {Name: (string len 5, not read), Replicas: 3, ") {
		t.Errorf("entry value r = %+v (found %v), want the request with Replicas 3", r, ok)
	}
	// 値の空間（0027 の案B）。カーネルがコピーした g のスタックの範囲と、/proc/<pid>/mem のアリーナの表で決まる。
	// &request{...} は main の外に出ず（go build -gcflags=-m で does not escape）、&meta{...} はヒープに移る。
	if r, _ := value(entry, "r"); r.Space != domain.SpaceRegister || r.PointsTo != domain.SpaceStack {
		t.Errorf("entry value r is in %q and points to %q, want register and stack", r.Space, r.PointsTo)
	} else if meta := field(r, "Meta"); meta.Space != domain.SpaceStack || meta.PointsTo != domain.SpaceHeap {
		t.Errorf("r.Meta is in %q and points to %q, want stack and heap", meta.Space, meta.PointsTo)
	}
	if total, ok := value(exit, "total"); !b.Optimized && (!ok || total.Text != "13") {
		t.Errorf("return value total = %+v (found %v), want 13", total, ok)
	}
	// interface の中身の型と値（data ワードがポインタそのものの型と、値を指す型）。
	desc := domain.Probe{ID: "describe", Component: "target", Function: "main.describe", Detail: domain.DetailFull}
	if err := contract.SetProbes(ctx, s, []domain.Probe{desc}); err != nil {
		t.Fatal(err)
	}
	tg.send(t, "desc")
	select {
	case te := <-s.Events():
		e := eventOf(t, te)
		body, _ := value(e, "body")
		st, _ := value(e, "st")
		if body.ConcreteType != "*main.owner" || body.Text != `interface {}(*main.owner) *main.owner {Name: (string len 4, not read), ID: ""}` {
			t.Errorf("describe value body = %+v", body)
		}
		if st.ConcreteType != "main.code" || st.Text != "interface {}(main.code) 2" {
			t.Errorf("describe value st = %+v", st)
		}
		if len(e.Values) != 1 {
			t.Errorf("DetailFull recorded %d frames of values, want only the observed frame (0009)", len(e.Values))
		}
	case <-time.After(contract.WaitTimeout):
		t.Fatal("no event for main.describe")
	}
	// 中身の型の記述子のページがメモリに載っていなくても、中身を読む（#686）。target は "drop" の行で、*main.owner の
	// 記述子のページを外してから describe を呼ぶ。中身は 4 KiB の境目までコピーするので、後ろのフィールドは切れることがある。
	tg.send(t, "drop")
	select {
	case te := <-s.Events():
		e := eventOf(t, te)
		body, _ := value(e, "body")
		if body.ConcreteType != "*main.owner" || !strings.HasPrefix(body.Text, "interface {}(*main.owner) *main.owner {") {
			t.Errorf("describe value body with the type descriptor page dropped = %+v", body)
		}
	case <-time.After(contract.WaitTimeout):
		t.Fatal("no event for main.describe after dropping the type descriptor page")
	}

	// 詳しく記録する関数の観測（DetailFull）は、ポインタの先をディープコピーする（#598）。カーネルのプログラムでコピーした値を確かめる。
	deep := probe()
	deep.Detail = domain.DetailFull
	if err := contract.SetProbes(ctx, s, []domain.Probe{deep}); err != nil {
		t.Fatal(err)
	}
	tg.send(t, "deep")
	select {
	case te := <-s.Events():
		e := eventOf(t, te)
		r, _ := value(e, "r")
		want := `*main.request {Name: "deep", Replicas: 3, Meta: *main.meta {Owner: *main.owner {Name: (string len 10, not read), ID: (string len 7, not read)}}, ` +
			`Items: []*main.item len: 1, cap: 1, [*main.item {Key: []uint8 len: 6, cap: 8, (not read), Rev: 7}], `
		if !strings.HasPrefix(r.Text, want) || !strings.HasSuffix(r.Text, `Tags: main.labels len: 2, cap: 2, ["a","b"]}`) {
			t.Errorf("deep entry value r = %s\nwant the prefix %s and the tags", r.Text, want)
		}
	case <-time.After(contract.WaitTimeout):
		t.Fatal("no event for the deep probe")
	}

	// 条件を満たさない呼び出しはイベントにしない。
	cond := probe()
	cond.Condition = `r.Name == "match"`
	if err := contract.SetProbes(ctx, s, []domain.Probe{cond}); err != nil {
		t.Fatal(err)
	}
	tg.send(t, "other")
	tg.send(t, "match")
	select {
	case te := <-s.Events():
		e := eventOf(t, te)
		if e.Extracted["name"] != "match" {
			t.Errorf("conditional probe fired for %q", e.Extracted["name"])
		}
	case <-time.After(contract.WaitTimeout):
		t.Fatal("no event for the matching call")
	}

	// 最適化したビルドでは label が handle に埋め込まれる。埋め込まれた箇所でも1回だけ発火し、2番目のフレームは
	// 呼び出し側の handle の呼び出しの行になる（-N -l では本体の入口で、2番目のフレームは戻りアドレスから同じ行になる）。
	inl := inlinedProbe()
	inl.Extract = []domain.Extraction{{Name: "owner", Expr: "o.Name"}}
	if err := contract.SetProbes(ctx, s, []domain.Probe{inl}); err != nil {
		t.Fatal(err)
	}
	tg.send(t, "inl")
	select {
	case te := <-s.Events():
		e := eventOf(t, te)
		if e.Extracted["owner"] != "owner-inl" {
			t.Errorf("inlined probe Extracted = %v, want owner=owner-inl", e.Extracted)
		}
		callLine := testtarget.Line(t, "// probe:call")
		if len(e.Stack) < 3 || e.Stack[0].Function != "main.label" || e.Stack[1].Function != "main.handle" ||
			e.Stack[1].Line != callLine || !strings.HasSuffix(e.Stack[1].File, "testdata/target/main.go") ||
			e.Stack[2].Function != "main.main" {
			t.Errorf("inlined probe stack = %+v, want main.label, main.handle at main.go:%d, main.main", e.Stack, callLine)
		}
	case <-time.After(contract.WaitTimeout):
		t.Fatal("no event for main.label")
	}
	select {
	case te := <-s.Events():
		e := eventOf(t, te)
		t.Errorf("main.label fired twice for one call: %+v", e)
	case <-time.After(200 * time.Millisecond):
	}

	// ownerName は label の中に埋め込まれ、その label が handle に埋め込まれる。スタックは内側から順に並ぶ。
	nestedProbe := domain.Probe{ID: "owner-name", Component: "target", Function: "main.ownerName", Detail: domain.DetailStep}
	if err := contract.SetProbes(ctx, s, []domain.Probe{nestedProbe}); err != nil {
		t.Fatal(err)
	}
	tg.send(t, "nested")
	select {
	case te := <-s.Events():
		e := eventOf(t, te)
		nestedLine, callLine := testtarget.Line(t, "// probe:nested"), testtarget.Line(t, "// probe:call")
		if len(e.Stack) < 4 || e.Stack[0].Function != "main.ownerName" ||
			e.Stack[1].Function != "main.label" || e.Stack[1].Line != nestedLine ||
			e.Stack[2].Function != "main.handle" || e.Stack[2].Line != callLine || e.Stack[3].Function != "main.main" {
			t.Errorf("nested inlined stack = %+v, want main.ownerName, main.label:%d, main.handle:%d, main.main", e.Stack, nestedLine, callLine)
		}
	case <-time.After(contract.WaitTimeout):
		t.Fatal("no event for main.ownerName")
	}

	// Kubernetes でよく出る形: 名前のある文字列の型（types.UID と同じ）、ヒープに移した変数（DWARF の名前が &tag）、
	// 型引数のある関数の中の行（本体は形の関数にある）。後の2つは -N -l のビルドで確かめる。
	shapes := []domain.Probe{{ID: "named-string", Component: "target", Function: "main.handle", Detail: domain.DetailStep,
		Extract: []domain.Extraction{{Name: "id", Expr: "r.Meta.Owner.ID"}, {Name: "tags", Expr: "len(r.Tags)"}}}}
	if !b.Optimized {
		shapes = append(shapes,
			domain.Probe{ID: "escaped", Component: "target", Function: "main.handle", Detail: domain.DetailStep,
				File: targetFile, Line: testtarget.Line(t, "// probe:escape"),
				Extract: []domain.Extraction{{Name: "tag", Expr: "tag"}}},
			domain.Probe{ID: "generic-line", Component: "target", Function: "main.(*queue[string]).add", Detail: domain.DetailStep,
				File: targetFile, Line: testtarget.Line(t, "// probe:generic"),
				Extract: []domain.Extraction{{Name: "item", Expr: "item"}}})
	}
	if err := contract.SetProbes(ctx, s, shapes); err != nil {
		t.Fatal(err)
	}
	tg.send(t, "shape")
	want := map[domain.ProbeID][2]string{"named-string": {"id", "id-shape"}, "escaped": {"tag", "id-shape"}, "generic-line": {"item", "shape"}}
	for range shapes {
		select {
		case te := <-s.Events():
			e := eventOf(t, te)
			if e.Probe == "named-string" && e.Extracted["tags"] != "2" {
				t.Errorf("named slice: Extracted = %v, want tags=2", e.Extracted)
			}
			if w := want[e.Probe]; e.Extracted[w[0]] != w[1] {
				t.Errorf("probe %q Extracted = %v, want %s=%s", e.Probe, e.Extracted, w[0], w[1])
			}
		case <-time.After(contract.WaitTimeout):
			t.Fatalf("missing events for %v", shapes)
		}
	}

	// 入口では名前のある戻り値を読めない。
	bad := probe()
	bad.Extract = []domain.Extraction{{Name: "total", Expr: "total"}}
	if err := contract.SetProbes(ctx, s, []domain.Probe{bad}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("SetProbes reading a named result at the entry: %v, want ErrInvalidArgument", err)
	}

	if err := s.Detach(ctx); err != nil {
		t.Fatal(err)
	}
	if got := tg.send(t, "after"); got != "handled after 13" {
		t.Errorf("target answered %q after Detach", got)
	}
}

// value は、イベントの先頭のフレームの値から、名前が name の引数かローカル変数を探す。
// eventOf は、追跡が流したものが観測したイベントならそれを返す。捨てた数の知らせなら、テストを止める。
func eventOf(t *testing.T, te domain.TracerEvent) domain.Event {
	t.Helper()
	if te.Event == nil {
		t.Fatalf("got %+v, want an event", te)
	}
	return *te.Event
}

func value(e domain.Event, name string) (domain.Value, bool) {
	if len(e.Values) == 0 {
		return domain.Value{}, false
	}
	for _, v := range append(append([]domain.Value{}, e.Values[0].Args...), e.Values[0].Locals...) {
		if v.Name == name {
			return v, true
		}
	}
	return domain.Value{}, false
}

// field は、ポインタの値 v の先の構造体のフィールド name を探す。なければゼロ値。
func field(v domain.Value, name string) domain.Value {
	if len(v.Children) != 1 {
		return domain.Value{}
	}
	for _, c := range v.Children[0].Children {
		if c.Name == name {
			return c
		}
	}
	return domain.Value{}
}
