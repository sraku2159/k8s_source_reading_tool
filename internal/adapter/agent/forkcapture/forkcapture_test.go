package forkcapture_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/forkcapture"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/forksnap"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

const syncDeployment = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment"

// target は、スナップショットを取るプロセス。BinaryPath は TestMain で作る。
var target = domain.Process{Component: "kube-controller-manager", PID: 101}

const builtBinary = "the binary the process was started from"

func TestMain(m *testing.M) { os.Exit(runWithBinary(m)) }

func runWithBinary(m *testing.M) int {
	dir, err := os.MkdirTemp("", "forkcapture-build-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	target.BinaryPath = filepath.Join(dir, "kube-controller-manager")
	if err := os.WriteFile(target.BinaryPath, []byte(builtBinary), 0o755); err != nil {
		panic(err)
	}
	return m.Run()
}

// world は、フェイクのヘルパーと gcore と Delve が共有する、フェイクのプロセスとスナップショット。
type world struct {
	mu       sync.Mutex
	nextPID  int
	children map[int]forksnap.Hit // スナップショットの pid から、スナップショットを取ったときの当たり
	alive    map[int]bool         // 捨てていないスナップショット
	sessions map[int]*forkSession
	// dumpErr は Dump が返すエラー。gate は、閉じるまで Dump を待たせる。
	dumpErr error
	gate    chan struct{}
	dumping int // Dump の中にいる数
}

func newWorld() *world {
	return &world{nextPID: 5000, children: map[int]forksnap.Hit{}, alive: map[int]bool{}, sessions: map[int]*forkSession{}}
}

// Fork は forkcapture.Forker を満たす。
func (w *world) Fork(_ context.Context, p domain.Process) (forkcapture.ForkSession, error) {
	if p.PID != target.PID {
		return nil, fmt.Errorf("fake forker: PID %d: %w", p.PID, domain.ErrNotFound)
	}
	s := &forkSession{w: w, hits: make(chan forksnap.Hit, 64), counts: map[string]int{}}
	w.mu.Lock()
	w.sessions[p.PID] = s
	w.mu.Unlock()
	return s, nil
}

// hit は、target が function の入口に当たったことにする（ヘルパーと同じく、計画にあって上限に達していなければスナップショットを取る）。
func (w *world) hit(function string, g int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := w.sessions[target.PID]
	if s == nil || s.closed {
		return
	}
	limit, ok := s.limits[function]
	if !ok || s.counts[function] >= limit {
		return
	}
	s.counts[function]++
	w.nextPID++
	h := forksnap.Hit{Function: function, TID: 7, Goroutine: g, Child: w.nextPID, Paused: 2 * time.Millisecond, At: time.Now()}
	w.children[h.Child] = h
	w.alive[h.Child] = true
	s.hits <- h
}

func (w *world) discard(pid int) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.alive[pid] {
		return fmt.Errorf("fake: %d is not a live copy", pid)
	}
	delete(w.alive, pid)
	return nil
}

// Dump は forkcapture.Dumper を満たす。スナップショットを取ったときの関数と goroutine を書く（大きさを見るため、同じ文字で水増しする）。
func (w *world) Dump(_ context.Context, pid int, core string) error {
	w.mu.Lock()
	h, ok := w.children[pid]
	alive, err, gate := w.alive[pid], w.dumpErr, w.gate
	w.dumping++
	w.mu.Unlock()
	if gate != nil {
		<-gate
	}
	w.mu.Lock()
	w.dumping--
	w.mu.Unlock()
	if err != nil {
		return err
	}
	if !ok || !alive {
		return fmt.Errorf("fake gcore: %d is not a live copy", pid)
	}
	b, _ := json.Marshal(fakeCore{Function: h.Function, Goroutine: h.Goroutine, Pad: strings.Repeat("0", 1<<16)})
	return os.WriteFile(core, b, 0o600)
}

type fakeCore struct {
	Function  string
	Goroutine int64
	Pad       string
}

// OpenDump は agent.DumpOpener を満たす。スナップショットを取ったときのバイナリでなければ開けない。
func (w *world) OpenDump(_ context.Context, core, binary string) (port.SnapshotView, error) {
	if b, err := os.ReadFile(binary); err != nil || string(b) != builtBinary {
		return nil, fmt.Errorf("fake delve: binary %q = %q, %v; want the one the process was started from", binary, b, err)
	}
	b, err := os.ReadFile(core)
	if err != nil {
		return nil, err
	}
	var c fakeCore
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	return fakeView{c: c}, nil
}

type fakeView struct{ c fakeCore }

func (v fakeView) Goroutines(context.Context) ([]domain.Goroutine, error) {
	return []domain.Goroutine{{ID: domain.GoroutineID(v.c.Goroutine), Current: domain.Frame{Function: v.c.Function}}}, nil
}

func (v fakeView) Stack(_ context.Context, g domain.GoroutineID, _ int) ([]domain.Frame, []domain.FrameValues, error) {
	if g != domain.GoroutineID(v.c.Goroutine) {
		return nil, nil, domain.ErrNotFound
	}
	return []domain.Frame{{Function: v.c.Function}}, []domain.FrameValues{{}}, nil
}

func (fakeView) LoadValue(context.Context, domain.ValueRef) (domain.Value, error) {
	return domain.Value{}, domain.ErrNotFound
}
func (fakeView) Close(context.Context) error { return nil }

type forkSession struct {
	w      *world
	hits   chan forksnap.Hit
	limits map[string]int
	counts map[string]int
	closed bool
}

func (s *forkSession) SetFunctions(_ context.Context, targets []forksnap.Target) error {
	limits := map[string]int{}
	for _, t := range targets {
		if t.Function != syncDeployment {
			return fmt.Errorf("fake forker: %s: %w", t.Function, domain.ErrNotFound)
		}
		limits[t.Function] = t.Limit
	}
	s.w.mu.Lock()
	s.limits = limits
	s.w.mu.Unlock()
	return nil
}

func (s *forkSession) Hits() <-chan forksnap.Hit { return s.hits }

func (s *forkSession) Err() error { return nil }

func (s *forkSession) Close(context.Context) error {
	s.w.mu.Lock()
	defer s.w.mu.Unlock()
	if !s.closed {
		s.closed = true
		close(s.hits)
		delete(s.w.sessions, target.PID)
	}
	return nil
}

func newCaptures(t *testing.T, w *world, dir string) *forkcapture.Captures {
	t.Helper()
	return newCapturesPending(t, w, dir, 0)
}

func newCapturesPending(t *testing.T, w *world, dir string, pending int) *forkcapture.Captures {
	t.Helper()
	c, err := forkcapture.New(forkcapture.Config{Dir: dir, Forker: w, Dumper: w, Opener: w, Discard: w.discard, Pending: pending})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c
}

func newFixture(t *testing.T) contract.CaptureFixture {
	w := newWorld()
	dir, p := t.TempDir(), built(t)
	c := newCaptures(t, w, dir)
	remove := func(t *testing.T, path string) {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	return contract.CaptureFixture{
		Capturer: c, Store: c, Target: p, Function: syncDeployment,
		Trigger:     func(*testing.T) { w.hit(syncDeployment, 21) },
		Missing:     domain.Process{Component: target.Component, PID: 999},
		Running:     func(*testing.T, domain.Process) bool { return true },
		RemoveBuild: func(t *testing.T) { remove(t, p.BinaryPath) },
		LoseBinary: func(t *testing.T, id domain.CaptureID) {
			remove(t, p.BinaryPath)
			remove(t, filepath.Join(dir, string(id)+".bin"))
		},
	}
}

func TestCapturer(t *testing.T)     { contract.RunCapturer(t, newFixture) }
func TestCaptureStore(t *testing.T) { contract.RunCaptureStore(t, newFixture) }

func plan(limit int, maxBytes int64) domain.CapturePlan {
	return domain.CapturePlan{Targets: []domain.CaptureTarget{{Function: syncDeployment, Limit: limit}}, MaxBytes: maxBytes}
}

func drain(t *testing.T, s port.CaptureSession) []domain.CaptureEvent {
	t.Helper()
	if err := s.Close(t.Context()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	var out []domain.CaptureEvent
	for e := range s.Events() {
		out = append(out, e)
	}
	return out
}

func kinds(events []domain.CaptureEvent) []string {
	var out []string
	for _, e := range events {
		s := string(e.Kind)
		if e.Reason != "" {
			s += ":" + string(e.Reason)
		}
		out = append(out, s)
	}
	return out
}

// スナップショットは縮めて置き、捨て、権限は所有者だけ。起動し直しても一覧に残り、開ける。開いて伸ばしたファイルは閉じると消える。
func TestStoresCompressedAndSurvivesRestart(t *testing.T) {
	w := newWorld()
	dir := t.TempDir()
	c := newCaptures(t, w, dir)
	s, err := c.Capture(t.Context(), target)
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if err := s.SetPlan(t.Context(), plan(1, 0)); err != nil {
		t.Fatalf("SetPlan: %v", err)
	}
	w.hit(syncDeployment, 21)
	events := drain(t, s)
	if got := kinds(events); !slices.Equal(got, []string{"taken"}) {
		t.Fatalf("events %v, want one taken", got)
	}
	x := events[0].Capture
	if len(w.alive) != 0 {
		t.Errorf("copies left alive: %v", w.alive)
	}
	if x.DiskUsage <= 0 || x.DiskUsage >= 1<<16 {
		t.Errorf("DiskUsage %d, want the compressed size (well below the 64 KiB dump)", x.DiskUsage)
	}
	if !strings.HasPrefix(string(x.ID), string(target.Component)+"-") {
		t.Errorf("ID %q, want it to start with the component name", x.ID)
	}
	for _, suffix := range []string{".core.zst", ".json"} {
		info, err := os.Stat(filepath.Join(dir, string(x.ID)+suffix))
		if err != nil {
			t.Fatalf("stat %s: %v", suffix, err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s mode %v, want 0600", suffix, info.Mode().Perm())
		}
	}

	again := newCaptures(t, w, dir)
	list, err := again.List(t.Context())
	if err != nil || len(list) != 1 || list[0] != x { // At は UTC で単調時計を持たないので == で比べられる
		t.Fatalf("List after restart = %+v, %v; want [%+v]", list, err, x)
	}
	v, err := again.Open(t.Context(), x.ID)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if frames, _, err := v.Stack(t.Context(), 21, 0); err != nil || len(frames) == 0 || frames[0].Function != syncDeployment {
		t.Errorf("Stack = %v, %v", frames, err)
	}
	if err := v.Close(t.Context()); err != nil {
		t.Fatalf("view Close: %v", err)
	}
	if err := v.Close(t.Context()); err != nil {
		t.Errorf("second view Close: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".*")); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

// take は、process の入口に n 回当ててスナップショットを取り、返す。
func take(t *testing.T, w *world, c *forkcapture.Captures, process domain.Process, n int) []domain.Capture {
	t.Helper()
	s, err := c.Capture(t.Context(), process)
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if err := s.SetPlan(t.Context(), plan(n, 0)); err != nil {
		t.Fatalf("SetPlan: %v", err)
	}
	for range n {
		w.hit(syncDeployment, 21)
	}
	var out []domain.Capture
	for _, e := range drain(t, s) {
		if e.Kind != domain.CaptureTaken {
			t.Fatalf("event %+v, want taken", e)
		}
		out = append(out, e.Capture)
	}
	if len(out) != n {
		t.Fatalf("took %d captures, want %d", len(out), n)
	}
	return out
}

// built は、コンポーネントをビルドしたことにして、そのバイナリで動くプロセスを返す。
func built(t *testing.T) domain.Process {
	t.Helper()
	p := target
	p.BinaryPath = filepath.Join(t.TempDir(), "kube-controller-manager")
	if err := os.WriteFile(p.BinaryPath, []byte(builtBinary), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// openAndClose は、x を開いて入口のフレームを読み、閉じる。
func openAndClose(t *testing.T, c *forkcapture.Captures, x domain.Capture) {
	t.Helper()
	v, err := c.Open(t.Context(), x.ID)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if frames, _, err := v.Stack(t.Context(), 21, 0); err != nil || len(frames) == 0 || frames[0].Function != syncDeployment {
		t.Errorf("Stack = %v, %v", frames, err)
	}
	if err := v.Close(t.Context()); err != nil {
		t.Errorf("view Close: %v", err)
	}
}

func files(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// ビルドし直して前のビルドが消えても、前に取ったスナップショットを開ける。同じビルドのものは1つのバイナリを共有し、
// 全部消すとバイナリも消える（#976）。
func TestOpensAfterTheBuildIsRemoved(t *testing.T) {
	w := newWorld()
	dir := t.TempDir()
	c := newCaptures(t, w, dir)
	p := built(t)
	taken := take(t, w, c, p, 2)
	if err := os.Remove(p.BinaryPath); err != nil {
		t.Fatal(err)
	}

	list, err := c.List(t.Context())
	if err != nil || !slices.Equal(list, taken) {
		t.Fatalf("List after the build is removed = %+v, %v; want %+v", list, err, taken)
	}
	a, b := list[0], list[1]
	if a.Missing || a.Binary == "" || a.Binary != b.Binary || a.BinaryDiskUsage <= 0 {
		t.Errorf("binaries = %+v and %+v, want one shared binary", a, b)
	}
	if got, want := domain.CaptureDiskUsage(list), a.DiskUsage+b.DiskUsage+a.BinaryDiskUsage; got != want {
		t.Errorf("CaptureDiskUsage = %d, want %d (the shared binary once)", got, want)
	}
	openAndClose(t, newCaptures(t, w, dir), a)

	for _, x := range list {
		if err := c.Delete(t.Context(), x.ID); err != nil {
			t.Fatalf("Delete: %v", err)
		}
	}
	if left := files(t, dir); len(left) != 0 {
		t.Errorf("files after deleting every capture: %v, want none", left)
	}
}

// バイナリを残すようにする前に取ったものは、取ったときのビルドがまだあれば、起動したときに残す。もうなければ、開けない
// ことを一覧に出し、開くと、ビルドし直したために消えたことが分かるエラーを返す（#976）。
func TestCapturesWithoutKeptBinary(t *testing.T) {
	w := newWorld()
	dir := t.TempDir()
	c := newCaptures(t, w, dir)
	p := built(t)
	x := take(t, w, c, p, 1)[0]
	kept := filepath.Join(dir, string(x.ID)+".bin")
	if err := os.Remove(kept); err != nil {
		t.Fatal(err)
	}
	list, err := c.List(t.Context())
	if err != nil || len(list) != 1 || list[0].Missing || list[0].BinaryDiskUsage != 0 {
		t.Fatalf("List while the build is there = %+v, %v; want it openable without a kept binary", list, err)
	}
	openAndClose(t, c, x)

	newCaptures(t, w, dir)
	if _, err := os.Stat(kept); err != nil {
		t.Fatalf("the binary is not kept after the restart: %v", err)
	}

	for _, path := range []string{kept, p.BinaryPath} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	c = newCaptures(t, w, dir)
	if list, err = c.List(t.Context()); err != nil || len(list) != 1 || !list[0].Missing {
		t.Errorf("List after the build is gone = %+v, %v; want it listed as missing", list, err)
	}
	if _, err := c.Open(t.Context(), x.ID); !errors.Is(err, domain.ErrNotFound) || !strings.Contains(err.Error(), "built again") {
		t.Errorf("Open after the build is gone = %v, want ErrNotFound with the reason", err)
	}
	if err := c.Delete(t.Context(), x.ID); err != nil {
		t.Errorf("Delete: %v", err)
	}
}

// 開いたまま、または置く途中でエージェントが終わると、圧縮していないコアダンプや、目録のないファイルが残る。次に起動した
// ときに消し、取り終えたスナップショットは残す（#975）。
func TestRemovesLeftoversOfThePreviousAgent(t *testing.T) {
	w := newWorld()
	dir := t.TempDir()
	c := newCaptures(t, w, dir)
	x := take(t, w, c, target, 1)[0]
	want := files(t, dir)
	if _, err := c.Open(t.Context(), x.ID); err != nil { // 閉じずに、次のエージェントに替わる。
		t.Fatalf("Open: %v", err)
	}
	if err := os.Mkdir(filepath.Join(dir, ".dump-1"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"half.core.zst", "half.bin", "half.json.tmp", ".half.json.tmp-1"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := files(t, dir); len(got) != len(want)+6 {
		t.Fatalf("files before the restart = %v, want the leftovers beside %v", got, want)
	}

	again := newCaptures(t, w, dir)
	if got := files(t, dir); !slices.Equal(got, want) {
		t.Errorf("files after the restart = %v, want %v", got, want)
	}
	openAndClose(t, again, x)
}

// MaxBytes に達したら、スナップショットを捨てて domain.CaptureOverBudget で知らせる。
func TestOverBudget(t *testing.T) {
	w := newWorld()
	c := newCaptures(t, w, t.TempDir())
	s, err := c.Capture(t.Context(), target)
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if err := s.SetPlan(t.Context(), plan(3, 1)); err != nil {
		t.Fatalf("SetPlan: %v", err)
	}
	w.hit(syncDeployment, 21)
	w.hit(syncDeployment, 22)
	events := drain(t, s)
	if got := kinds(events); !slices.Equal(got, []string{"taken", "skipped:over-budget"}) {
		t.Errorf("events %v, want taken then over-budget", got)
	}
	if len(w.alive) != 0 {
		t.Errorf("copies left alive: %v", w.alive)
	}
}

// コアダンプを取っているあいだに待たせる数（Pending）を超えた当たりは、スナップショットを捨てて domain.CaptureBusy で知らせる。
func TestBusyWhileDumping(t *testing.T) {
	w := newWorld()
	w.gate = make(chan struct{})
	c := newCapturesPending(t, w, t.TempDir(), 1)
	s, err := c.Capture(t.Context(), target)
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if err := s.SetPlan(t.Context(), plan(5, 0)); err != nil {
		t.Fatalf("SetPlan: %v", err)
	}
	// 1つ目は Dump で待ち、2つ目は待たせる列（容量1）に入り、3つ目は溢れる。
	w.hit(syncDeployment, 21)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		w.mu.Lock()
		n := w.dumping
		w.mu.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the first dump did not start")
		}
	}
	w.hit(syncDeployment, 22)
	w.hit(syncDeployment, 23)
	busy := waitFor(t, s.Events(), domain.CaptureSkipped)
	if busy.Reason != domain.CaptureBusy || busy.Goroutine != 23 {
		t.Errorf("skipped %+v, want goroutine 23 busy", busy)
	}
	close(w.gate)
	if got := kinds(drain(t, s)); !slices.Equal(got, []string{"taken", "taken"}) {
		t.Errorf("events after the busy one %v, want two taken", got)
	}
	if len(w.alive) != 0 {
		t.Errorf("copies left alive: %v", w.alive)
	}
}

func waitFor(t *testing.T, events <-chan domain.CaptureEvent, kind domain.CaptureEventKind) domain.CaptureEvent {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case e := <-events:
			if e.Kind == kind {
				return e
			}
			t.Fatalf("got %s before %s", e.Kind, kind)
		case <-timeout:
			t.Fatalf("no %s event", kind)
		}
	}
}

// コアダンプを取れなかったら、スナップショットを捨てて domain.CaptureFailed で理由を知らせ、ファイルを残さない。
func TestDumpFails(t *testing.T) {
	w := newWorld()
	w.dumpErr = errors.New("gcore: ptrace: Operation not permitted")
	dir := t.TempDir()
	c := newCaptures(t, w, dir)
	s, err := c.Capture(t.Context(), target)
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if err := s.SetPlan(t.Context(), plan(1, 0)); err != nil {
		t.Fatalf("SetPlan: %v", err)
	}
	w.hit(syncDeployment, 21)
	events := drain(t, s)
	if got := kinds(events); !slices.Equal(got, []string{"skipped:failed"}) || !strings.Contains(events[0].Err, "Operation not permitted") {
		t.Errorf("events %+v, want one failed with the reason", events)
	}
	if len(w.alive) != 0 {
		t.Errorf("copies left alive: %v", w.alive)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("files left: %v", entries)
	}
}

// ファイルの名前にできない ID は、そういうスナップショットはないものとして扱う（データディレクトリの外を読まない）。
func TestRejectsPathLikeIDs(t *testing.T) {
	c := newCaptures(t, newWorld(), t.TempDir())
	for _, id := range []domain.CaptureID{"../x", "a/b", ".hidden", ""} {
		if _, err := c.Open(t.Context(), id); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("Open(%q) = %v, want ErrNotFound", id, err)
		}
		if err := c.Delete(t.Context(), id); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("Delete(%q) = %v, want ErrNotFound", id, err)
		}
	}
}

// pausable は、Delve を付けるあいだ止められるアタッチ。
// forkcapture は、エージェントがデバッガを付けるあいだ止められる実装（agent.PausableCaptures）。
var _ agent.PausableCaptures = (*forkcapture.Captures)(nil)

type pausable = agent.PausableCaptureSession

// expect は、次に届く出来事の種類が want であることを確かめ、その出来事を返す。
func expect(t *testing.T, s port.CaptureSession, want domain.CaptureEventKind) domain.CaptureEvent {
	t.Helper()
	select {
	case e := <-s.Events():
		if e.Kind != want {
			t.Fatalf("event = %+v, want %s", e, want)
		}
		return e
	case <-time.After(5 * time.Second):
		t.Fatalf("no %s event", want)
		return domain.CaptureEvent{}
	}
}

func helperLimit(w *world) (int, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	s, ok := w.sessions[target.PID]
	if !ok {
		return 0, false
	}
	limit, ok := s.limits[syncDeployment]
	return limit, ok
}

func attach(t *testing.T, c *forkcapture.Captures, paused bool, limit int) pausable {
	t.Helper()
	capture := c.Capture
	if paused {
		capture = c.CapturePaused
	}
	s, err := capture(t.Context(), target)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetPlan(t.Context(), plan(limit, 0)); err != nil {
		t.Fatal(err)
	}
	return s.(pausable)
}

// Pause でヘルパーを外し、止めているあいだの当たりは取らない。Resume で付け直し、上限の残りの数だけ取る。
func TestPauseAndResume(t *testing.T) {
	w := newWorld()
	s := attach(t, newCaptures(t, w, t.TempDir()), false, 3)
	w.hit(syncDeployment, 21)
	expect(t, s, domain.CaptureTaken)
	if err := s.Pause(t.Context()); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	expect(t, s, domain.CapturePaused)
	if err := s.Pause(t.Context()); err != nil {
		t.Fatalf("second Pause: %v", err)
	}
	if _, attached := helperLimit(w); attached {
		t.Error("the helper is still attached while paused")
	}
	w.hit(syncDeployment, 22) // 止めているので取らない
	if err := s.Resume(t.Context()); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	expect(t, s, domain.CaptureResumed)
	if limit, _ := helperLimit(w); limit != 2 {
		t.Errorf("limit after Resume = %d, want 2 (3 minus the one already taken)", limit)
	}
	w.hit(syncDeployment, 23)
	w.hit(syncDeployment, 24)
	w.hit(syncDeployment, 25) // 上限を超えるので取らない
	var gs []domain.GoroutineID
	for _, e := range drain(t, s) {
		gs = append(gs, e.Capture.Goroutine)
	}
	if want := []domain.GoroutineID{23, 24}; !slices.Equal(gs, want) {
		t.Errorf("goroutines after Resume = %v, want %v", gs, want)
	}
}

// 受信側が読んでいなくても、通知を1つも捨てない。捨てると、スナップショットのファイルはあるのに、トレースにマークが付かない。
func TestKeepsEveryEventWithoutReader(t *testing.T) {
	const n = 300
	w := newWorld()
	c := newCapturesPending(t, w, t.TempDir(), n)
	s := attach(t, c, false, n)
	w.mu.Lock()
	w.dumpErr = errors.New("no core") // コアダンプの中身は見ないので、速く終わらせる
	w.mu.Unlock()
	for g := range n {
		w.hit(syncDeployment, int64(g+1))
		for { // フェイクのヘルパーの列（64）を溢れさせない
			w.mu.Lock()
			queued := len(w.sessions[target.PID].hits)
			w.mu.Unlock()
			if queued < 32 {
				break
			}
			time.Sleep(time.Millisecond)
		}
	}
	if err := s.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := drain(t, s); len(got) != n {
		t.Errorf("got %d events, want %d", len(got), n)
	}
}

// 止めているあいだに計画を変えても、Resume で新しい計画を付け直す。上限に達した関数は渡さない。
func TestSetPlanWhilePaused(t *testing.T) {
	w := newWorld()
	s := attach(t, newCaptures(t, w, t.TempDir()), false, 1)
	w.hit(syncDeployment, 21)
	expect(t, s, domain.CaptureTaken)
	if err := s.Pause(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPlan(t.Context(), plan(1, 0)); err != nil {
		t.Fatalf("SetPlan while paused: %v", err)
	}
	if err := s.Resume(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, ok := helperLimit(w); ok {
		t.Error("the function at its limit was passed to the helper")
	}
	if err := s.SetPlan(t.Context(), plan(2, 0)); err != nil {
		t.Fatal(err)
	}
	if limit, _ := helperLimit(w); limit != 1 {
		t.Errorf("limit after raising the plan = %d, want 1", limit)
	}
	w.hit(syncDeployment, 22)
	if got, want := kinds(drain(t, s)), []string{"paused", "resumed", "taken"}; !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
}

// Delve が付いているプロセスには、止めた状態でアタッチし、Resume で付ける。
func TestCapturePaused(t *testing.T) {
	w := newWorld()
	c := newCaptures(t, w, t.TempDir())
	s := attach(t, c, true, 1)
	expect(t, s, domain.CapturePaused)
	w.hit(syncDeployment, 21) // まだ付けていない
	if _, err := c.CapturePaused(t.Context(), target); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Errorf("second CapturePaused: err = %v, want ErrAlreadyExists", err)
	}
	if err := s.Resume(t.Context()); err != nil {
		t.Fatal(err)
	}
	w.hit(syncDeployment, 22)
	events := drain(t, s)
	if got, want := kinds(events), []string{"resumed", "taken"}; !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	if g := events[1].Capture.Goroutine; g != 22 {
		t.Errorf("goroutine = %d, want 22", g)
	}
}

// 付け直せなければ（プロセスが終わっていれば）、止めたままエラーを返す。Close はできる。
func TestResumeFails(t *testing.T) {
	w := newWorld()
	c := newCaptures(t, w, t.TempDir())
	other := target
	other.PID = 999
	s, err := c.CapturePaused(t.Context(), other)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.(pausable).Resume(t.Context()); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Resume: err = %v, want ErrNotFound", err)
	}
	if got, want := kinds(drain(t, s)), []string{"paused"}; !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
}
