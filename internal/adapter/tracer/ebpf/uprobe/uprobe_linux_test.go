//go:build linux

package uprobe_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/cilium/ebpf"
	"golang.org/x/sys/unix"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/expr"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/testtarget"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/uprobe"
)

func TestMain(m *testing.M) { testtarget.Main(m) }

// load は eBPF のプログラムを読み込む。権限がない（root でも CAP_BPF でもない）ときはテストを飛ばす。
// 検証器が断ったときなど、ほかのエラーでは失敗にする。
func load(t *testing.T) *uprobe.Objects {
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
	t.Cleanup(func() { o.Close() })
	return o
}

type probe struct {
	addr    uint64
	flags   uint32
	vars    []binfo.Var
	cond    string
	extract []string
	match   bool
	want    []string
}

func TestRecordsMatchExpressions(t *testing.T) {
	line := testtarget.MarkerLine(t)
	for _, b := range testtarget.Builds() {
		for _, how := range []uprobe.Method{uprobe.PMU, uprobe.Tracefs} {
			name := b.String() + "/pmu"
			if how == uprobe.Tracefs {
				name = b.String() + "/tracefs"
			}
			t.Run(name, func(t *testing.T) { run(t, b, how, line) })
		}
	}
}

func run(t *testing.T, b testtarget.Build, how uprobe.Method, line int) {
	o := load(t)
	path := testtarget.Binary(t, b)
	bin, err := binfo.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer bin.Close()
	fs, err := bin.Funcs("main.handle")
	if err != nil {
		t.Fatal(err)
	}
	f := fs[0]
	entry, err := bin.Vars(f, f.Entry)
	if err != nil {
		t.Fatal(err)
	}
	probes := []probe{{
		addr: f.Entry, flags: uprobe.FlagReturnAddress, vars: entry,
		extract: []string{"r.Name", "r.Meta.Owner.Name", "string(r.Items[r.Index].Key)", "r.Body.(*main.owner).Name", "r.Delta", "runtime.curg.goid"},
		match:   true, want: []string{"a", "owner-a", "k-a", "a", "-2", "1"},
	}, {
		addr: f.Entry, flags: uprobe.FlagReturnAddress, vars: entry, cond: "r.Err != nil",
	}}
	if !b.Optimized {
		var file string
		for _, s := range bin.SourceFiles("main.go") {
			if strings.HasSuffix(s, "testdata/target/main.go") {
				file = s
			}
		}
		addr, err := bin.LineAddr(f, file, line)
		if err != nil {
			t.Fatal(err)
		}
		vs, err := bin.Vars(f, addr)
		if err != nil {
			t.Fatal(err)
		}
		probes = append(probes, probe{addr: addr, vars: vs, extract: []string{"doubled"}, match: true, want: []string{"6"}})
	}
	rets, err := bin.Rets(f)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range rets {
		vs, err := bin.Vars(f, a)
		if err != nil {
			t.Fatal(err)
		}
		want := "13"
		if b.Optimized {
			want = ""
		}
		probes = append(probes, probe{addr: a, flags: uprobe.FlagReturnAddress, vars: vs, extract: []string{"total"}, match: true, want: []string{want}})
	}

	cmd := exec.Command(path)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill() //nolint:errcheck
	progs := make([]*expr.Program, len(probes))
	dup := map[uint64]int{}
	for i, p := range probes {
		if progs[i], err = expr.CompileWithValues(bin, p.vars, p.cond, p.extract); err != nil {
			t.Fatal(err)
		}
		if err := o.Set(p.addr, dup[p.addr], uint32(i), p.flags, progs[i]); err != nil {
			t.Fatal(err)
		}
		if dup[p.addr]++; dup[p.addr] > 1 {
			continue
		}
		off, err := bin.FileOffset(p.addr)
		if err != nil {
			t.Fatal(err)
		}
		l, err := o.Attach(path, off, cmd.Process.Pid, how)
		if err != nil {
			t.Fatalf("Attach(%#x): %v", p.addr, err)
		}
		defer l.Close()
	}
	stdin.Write([]byte("a\n")) //nolint:errcheck
	stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}

	seen := map[int]bool{}
	o.SetDeadline(time.Now().Add(2 * time.Second))
	for {
		r, err := o.Read()
		if errors.Is(err, os.ErrDeadlineExceeded) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		i := int(r.Probe)
		if i >= len(probes) || r.IP != probes[i].addr || int(r.PID) != cmd.Process.Pid {
			t.Fatalf("record %+v does not match a probe", r)
		}
		seen[i] = true
		p := probes[i]
		match, got := progs[i].Eval(r.Frame, 0)
		if match != p.match || (match && strings.Join(got, "|") != strings.Join(p.want, "|")) {
			t.Errorf("probe %d at %#x: Eval = %v %q, want %v %q", i, p.addr, match, got, p.match, p.want)
		}
		if len(r.Stack) == 0 || r.Stack[0] != p.addr {
			t.Errorf("probe %d: stack %#x does not start at %#x", i, r.Stack, p.addr)
		}
		if p.flags&uprobe.FlagReturnAddress != 0 {
			if fr, ok := bin.PCToFrame(r.RetAddr - 1); !ok || fr.Function != "main.main" {
				t.Errorf("probe %d: return address %#x is in %+v, want main.main", i, r.RetAddr, fr)
			}
		}
	}
	for i, p := range probes[:len(probes)-len(rets)] {
		if !seen[i] {
			t.Errorf("no record for probe %d at %#x", i, p.addr)
		}
	}
	returned := false
	for i := len(probes) - len(rets); i < len(probes); i++ {
		returned = returned || seen[i]
	}
	if !returned {
		t.Error("no record at a return of main.handle")
	}
	if n, err := o.Lost(); err != nil || n != 0 {
		t.Errorf("Lost = %d, %v", n, err)
	}
}

func TestCleanTracefs(t *testing.T) {
	const events = "/sys/kernel/tracing/uprobe_events"
	f, err := os.OpenFile(events, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Skipf("tracefs is not writable here: %v", err)
	}
	defer f.Close()
	path := testtarget.Binary(t, testtarget.Build{})
	bin, err := binfo.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer bin.Close()
	fs, err := bin.Funcs("main.handle")
	if err != nil {
		t.Fatal(err)
	}
	off, err := bin.FileOffset(fs[0].Entry)
	if err != nil {
		t.Fatal(err)
	}
	add := func(name string) {
		t.Helper()
		if _, err := fmt.Fprintf(f, "p:%s %s:0x%x\n", name, path, off); err != nil {
			t.Skipf("cannot add a uprobe in tracefs: %v", err)
		}
		t.Cleanup(func() { removeUprobe(name) })
	}
	old := time.Now().Add(-time.Hour).Unix()
	// 前のバージョンの形（コンテナの中の PID）で残った uprobe と、ほかの所有者が1時間前に作って残した uprobe は消す。
	legacy := "kaidoku_4194303/p1"
	stale := fmt.Sprintf("kaidoku_00000000000000aa/p1_%d", old)
	// ほかの所有者が作ったばかりの uprobe（まだ perf event を開く前かもしれない）は消さない。
	fresh := fmt.Sprintf("kaidoku_00000000000000bb/p1_%d", time.Now().Unix())
	// ほかの所有者が1時間前に作り、いまも perf event で使っている uprobe は、カーネルが消すのを断る（EBUSY）ので残る。
	busy := fmt.Sprintf("kaidoku_00000000000000cc/p1_%d", old)
	for _, name := range []string{legacy, stale, fresh, busy} {
		add(name)
	}
	fd := openTracepoint(t, busy)
	defer unix.Close(fd)

	if err := uprobe.CleanTracefs(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(events)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{legacy: false, stale: false, fresh: true, busy: true} {
		if got := strings.Contains(string(b), name); got != want {
			t.Errorf("after CleanTracefs, %s is there: %v, want %v\n%s", name, got, want, b)
		}
	}
}

// openTracepoint は、tracefs のイベント name の tracepoint の perf event を、このプロセスに開く。
func openTracepoint(t *testing.T, name string) int {
	t.Helper()
	id, err := os.ReadFile("/sys/kernel/tracing/events/" + name + "/id")
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.ParseUint(strings.TrimSpace(string(id)), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	attr := unix.PerfEventAttr{Type: unix.PERF_TYPE_TRACEPOINT, Config: n, Sample: 1, Wakeup: 1}
	attr.Size = uint32(unsafe.Sizeof(attr))
	fd, err := unix.PerfEventOpen(&attr, os.Getpid(), -1, -1, unix.PERF_FLAG_FD_CLOEXEC)
	if err != nil {
		t.Skipf("cannot open a perf event on %s: %v", name, err)
	}
	return fd
}

// removeUprobe は、テストが作った uprobe を消す（なければ何もしない）。
func removeUprobe(name string) {
	f, err := os.OpenFile("/sys/kernel/tracing/uprobe_events", os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "-:%s\n", name)
}

// MaxProbes は、カーネルのマップに置ける数と同じ。
func TestMaxProbesIsTheMapSize(t *testing.T) {
	o := load(t)
	set := func(i int) error { return o.Set(uint64(i), 0, uint32(i), 0, &expr.Program{}) }
	for i := range uprobe.MaxProbes {
		if err := set(i); err != nil {
			t.Fatalf("Set %d of %d: %v", i+1, uprobe.MaxProbes, err)
		}
	}
	if err := set(uprobe.MaxProbes); !errors.Is(err, unix.E2BIG) {
		t.Errorf("Set over MaxProbes = %v, want E2BIG", err)
	}
}
