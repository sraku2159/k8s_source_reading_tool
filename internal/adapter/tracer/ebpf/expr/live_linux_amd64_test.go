//go:build linux && amd64

package expr_test

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/expr"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/testtarget"
)

// ptraceOExitKill は PTRACE_O_EXITKILL（syscall パッケージにない）。
const ptraceOExitKill = 0x100000

// stopAt は bin を input を標準入力にして動かし、addrs の各番地にブレークポイント（int3）を置く。各番地で最初に
// 止まったときに fn を呼び、ブレークポイントを外して続ける。対象が終わるまで動かす。eBPF の uprobe と同じく、
// 番地に来た瞬間のレジスタとメモリを読むための、テスト用の小さな ptrace。
func stopAt(t *testing.T, bin, input string, addrs []uint64, fn func(addr uint64, regs []uint64, mem expr.Memory)) {
	t.Helper()
	runtime.LockOSThread() // ptrace の呼び出しは、対象を起動したスレッドからする
	defer runtime.UnlockOSThread()
	cmd := exec.Command(bin)
	cmd.Stdin = strings.NewReader(input)
	cmd.SysProcAttr = &syscall.SysProcAttr{Ptrace: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	defer syscall.Kill(pid, syscall.SIGKILL) //nolint:errcheck
	var ws syscall.WaitStatus
	if _, err := syscall.Wait4(pid, &ws, syscall.WALL, nil); err != nil {
		t.Fatal(err)
	}
	if err := syscall.PtraceSetOptions(pid, syscall.PTRACE_O_TRACECLONE|ptraceOExitKill); err != nil {
		t.Fatal(err)
	}
	orig := map[uint64][]byte{}
	for _, a := range addrs {
		b := make([]byte, 1)
		if _, err := syscall.PtracePeekData(pid, uintptr(a), b); err != nil {
			t.Fatal(err)
		}
		orig[a] = b
		if _, err := syscall.PtracePokeData(pid, uintptr(a), []byte{0xcc}); err != nil {
			t.Fatal(err)
		}
	}
	mem, err := os.Open(fmt.Sprintf("/proc/%d/mem", pid))
	if err != nil {
		t.Fatal(err)
	}
	defer mem.Close()
	cont := func(tid, sig int) {
		if err := syscall.PtraceCont(tid, sig); err != nil && err != syscall.ESRCH {
			t.Fatalf("PtraceCont(%d): %v", tid, err)
		}
	}
	cont(pid, 0)
	for {
		tid, err := syscall.Wait4(-1, &ws, syscall.WALL, nil)
		if err != nil {
			t.Fatal(err)
		}
		if ws.Exited() || ws.Signaled() {
			if tid == pid {
				return
			}
			continue
		}
		if !ws.Stopped() {
			continue
		}
		switch sig := ws.StopSignal(); {
		case sig == syscall.SIGTRAP && ws.TrapCause() == syscall.PTRACE_EVENT_CLONE:
			cont(tid, 0)
		case sig == syscall.SIGTRAP:
			var r syscall.PtraceRegs
			if err := syscall.PtraceGetRegs(tid, &r); err != nil {
				t.Fatal(err)
			}
			if o, ok := orig[r.Rip-1]; ok {
				r.Rip--
				fn(r.Rip, dwarfRegs(&r), mem)
				// 書き戻しは止まっているスレッド（tid）を通す。メモリはプロセスで共通だが、ptrace は停止中の tracee に
				// しか効かず、ブレークポイントがほかのスレッドで当たったとき pid のスレッドは動いている（ESRCH になる）。
				if _, err := syscall.PtracePokeData(tid, uintptr(r.Rip), o); err != nil {
					t.Fatal(err)
				}
				delete(orig, r.Rip)
				if err := syscall.PtraceSetRegs(tid, &r); err != nil {
					t.Fatal(err)
				}
			}
			cont(tid, 0)
		case sig == syscall.SIGSTOP: // 新しいスレッドの最初の停止
			cont(tid, 0)
		default:
			cont(tid, int(sig))
		}
	}
}

// dwarfRegs は amd64 のレジスタを DWARF の番号の順に並べる。
func dwarfRegs(r *syscall.PtraceRegs) []uint64 {
	return []uint64{r.Rax, r.Rdx, r.Rcx, r.Rbx, r.Rsi, r.Rdi, r.Rbp, r.Rsp,
		r.R8, r.R9, r.R10, r.R11, r.R12, r.R13, r.R14, r.R15, r.Rip}
}

type probe struct {
	addr    uint64
	vars    []binfo.Var
	cond    string
	extract []string
	match   bool
	want    []string
}

func TestEvalOnLiveProcess(t *testing.T) {
	line := testtarget.MarkerLine(t)
	for _, b := range testtarget.Builds() {
		t.Run(b.String(), func(t *testing.T) {
			bin := open(t, b)
			f := handle(t, bin)
			var probes []probe
			probes = append(probes, probe{
				addr: f.Entry, vars: entryVars(t, bin, f),
				extract: []string{
					"r.Name", "r.Meta.Owner.Name", "len(r.Items)", "string(r.Items[0].Key)", "r.Items[r.Index].Rev",
					"r.status", "r.Body.(*main.owner).Name", "r.Replicas + 1", "r.Ready", "r.Delta",
					"r.Body.(*main.meta).Owner.Name", "r.Items[5].Rev", "r.Name[0]", "runtime.curg.goid",
				},
				match: true,
				want:  []string{"a", "owner-a", "1", "k-a", "7", "2", "a", "4", "true", "-2", "", "", "97", "1"},
			}, probe{
				addr: f.Entry, vars: entryVars(t, bin, f),
				cond: `len(r.Items) > 0 && r.Name == "a" && r.Body != nil && r.Err == nil`, extract: []string{"r.Delta - 1"},
				match: true, want: []string{"-3"},
			}, probe{
				addr: f.Entry, vars: entryVars(t, bin, f), cond: "r.Err != nil || r.Replicas < 3",
			})
			if !b.Optimized { // 最適化したビルドでは、行の位置とローカル変数が残るとは限らない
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
				vs, err := bin.Vars(f, addr, line)
				if err != nil {
					t.Fatal(err)
				}
				probes = append(probes, probe{addr: addr, vars: vs, extract: []string{"doubled", "r.Name"}, match: true, want: []string{"6", "a"}})
				// 入口では、文字列の引数がレジスタ2つに分かれて置かれる（DW_OP_piece）。最適化したビルドでは
				// add は main に埋め込まれて、関数の本体が残らない。
				fs, err := bin.Funcs("main.(*queue[...]).add")
				if err != nil {
					t.Fatal(err)
				}
				g := fs[0]
				gvs, err := bin.Vars(g, g.Entry, 0)
				if err != nil {
					t.Fatal(err)
				}
				probes = append(probes, probe{addr: g.Entry, vars: gvs, extract: []string{"item", "len(item)"}, match: true, want: []string{"a", "1"}})
			}
			rets, err := bin.Rets(f)
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range rets {
				vs, err := bin.Vars(f, a, 0)
				if err != nil {
					t.Fatal(err)
				}
				// 最適化したビルドでは、戻る番地で名前のある戻り値に場所がない（読めない値になる）。
				want := "13"
				if b.Optimized {
					want = ""
				}
				probes = append(probes, probe{addr: a, vars: vs, extract: []string{"total"}, match: true, want: []string{want}})
			}

			progs := map[uint64][]*expr.Program{}
			var addrs []uint64
			for _, p := range probes {
				prog, err := expr.Compile(bin, p.vars, p.cond, p.extract)
				if err != nil {
					t.Fatalf("Compile(%q, %q) at %#x: %v", p.cond, p.extract, p.addr, err)
				}
				if len(progs[p.addr]) == 0 {
					addrs = append(addrs, p.addr)
				}
				progs[p.addr] = append(progs[p.addr], prog)
			}
			hits := map[uint64]bool{}
			stopAt(t, testtarget.Binary(t, b), "a\n", addrs, func(addr uint64, regs []uint64, mem expr.Memory) {
				hits[addr] = true
				for i, p := range probes {
					if p.addr != addr {
						continue
					}
					prog := progs[addr][countBefore(probes, i)]
					match, got := prog.Eval(expr.Run(prog, regs, mem), 0)
					if match != p.match || (match && strings.Join(got, "|") != strings.Join(p.want, "|")) {
						t.Errorf("at %#x, Eval(%q, %q) = %v %q, want %v %q\nops: %v", addr, p.cond, p.extract, match, got, p.match, p.want, prog.Ops)
					}
				}
			})
			// 入口、行、文字列の引数の入口と、少なくとも1つの戻る番地に来たこと。
			returned := false
			for _, a := range rets {
				returned = returned || hits[a]
			}
			for _, p := range probes[:len(probes)-len(rets)] {
				if !hits[p.addr] {
					t.Errorf("never stopped at %#x", p.addr)
				}
			}
			if !returned {
				t.Error("never stopped at a return of main.handle")
			}
		})
	}
}

// countBefore は、probes[i] と同じ番地の観測が、それより前にいくつあるか。
func countBefore(probes []probe, i int) int {
	n := 0
	for _, p := range probes[:i] {
		if p.addr == probes[i].addr {
			n++
		}
	}
	return n
}
