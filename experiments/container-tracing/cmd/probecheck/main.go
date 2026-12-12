// probecheck は、この箱の中で uprobe が付けられるかを、段階ごとに確かめる。
// BPF のプログラムは cilium/ebpf の asm で組むので、clang がなくても、arm64 でもそのままビルドできる。
// 段階: 環境（BTF、tracefs、uprobe の PMU、権限）→ map を作る → プログラムを読み込む → 記号を引く → 付ける → 当たった回数。
// 当たったときの bpf_get_current_pid_tgid（カーネルの最上位の PID の名前空間の値）も出し、箱の中の PID と比べる。
//
// 使い方: probecheck -bin <対象のバイナリ> -sym <記号> [-pid N] [-dur 3s] [-regs]
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/asm"
	"github.com/cilium/ebpf/link"
	"github.com/cilium/ebpf/rlimit"
)

type result struct {
	Arch            string            `json:"arch"`
	Env             map[string]string `json:"env"`
	Step            string            `json:"failed_step,omitempty"`
	Err             string            `json:"error,omitempty"`
	Hits            uint64            `json:"hits"`
	KernelTGID      uint64            `json:"kernel_tgid,omitempty"`
	TargetPIDInBox  int               `json:"target_pid_in_box,omitempty"`
	PIDNamespaceGap bool              `json:"pid_differs_from_box,omitempty"`
	Regs            *regsOut          `json:"regs,omitempty"`
}

func readFirst(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		var pe *os.PathError
		if errors.As(err, &pe) {
			return "error: " + pe.Err.Error()
		}
		return "error: " + err.Error()
	}
	return strings.TrimSpace(strings.SplitN(string(b), "\n", 2)[0])
}

func statusField(name string) string {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return "error"
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, name+":") {
			return strings.TrimSpace(strings.TrimPrefix(l, name+":"))
		}
	}
	return ""
}

func env() map[string]string {
	e := map[string]string{}
	e["kernel"] = readFirst("/proc/sys/kernel/osrelease")
	if _, err := os.Stat("/sys/kernel/btf/vmlinux"); err == nil {
		e["btf_vmlinux"] = "yes"
	} else {
		e["btf_vmlinux"] = "no"
	}
	mounts, _ := os.ReadFile("/proc/self/mounts")
	e["tracefs_mounted"] = fmt.Sprint(strings.Contains(string(mounts), " tracefs "))
	e["uprobe_pmu_type"] = readFirst("/sys/bus/event_source/devices/uprobe/type")
	e["yama_ptrace_scope"] = readFirst("/proc/sys/kernel/yama/ptrace_scope")
	e["perf_event_paranoid"] = readFirst("/proc/sys/kernel/perf_event_paranoid")
	e["unprivileged_bpf_disabled"] = readFirst("/proc/sys/kernel/unprivileged_bpf_disabled")
	e["cap_eff"] = statusField("CapEff")
	e["seccomp"] = statusField("Seccomp")
	return e
}

func main() {
	bin := flag.String("bin", "", "対象のバイナリ")
	sym := flag.String("sym", "main.tick", "付ける記号")
	pid := flag.Int("pid", 0, "このプロセスだけに付ける（0 ならすべて）")
	dur := flag.Duration("dur", 3*time.Second, "数える時間")
	tracefs := flag.String("tracefs", "", "空でなければ、perf の uprobe の PMU を使わず、この tracefs の uprobe_events で付ける")
	regs := flag.Bool("regs", false, "最初の引数、その指す先の item.Gen（-genoff）、フレームポインタでたどった戻り先も記録する（#122）")
	genOff := flag.Int("genoff", 16, "-regs で、最初の引数の指す先から読む8バイトの位置（spin の item.Gen は 16）")
	flag.Parse()

	r := result{Arch: runtime.GOARCH, Env: env(), TargetPIDInBox: *pid}
	fail := func(step string, err error) {
		r.Step, r.Err = step, err.Error()
		out(r)
		os.Exit(1)
	}
	// カーネル 5.11 からは memcg で数えるので不要だが、古いカーネルのために試す（失敗しても続ける）。
	if err := rlimit.RemoveMemlock(); err != nil {
		r.Env["remove_memlock"] = err.Error()
	}

	// 0 番に当たった回数、1 番に最後の pid_tgid を入れる。
	m, err := ebpf.NewMap(&ebpf.MapSpec{Type: ebpf.Array, KeySize: 4, ValueSize: 8, MaxEntries: 2})
	if err != nil {
		fail("map_create", err)
	}
	defer m.Close()

	insns := asm.Instructions{
		asm.Mov.Reg(asm.R9, asm.R1), // r9 = ctx（-regs で使う）
		asm.FnGetCurrentPidTgid.Call(),
		asm.Mov.Reg(asm.R6, asm.R0), // r6 = pid_tgid
		// 0 番を引いて 1 足す
		asm.StoreImm(asm.RFP, -4, 0, asm.Word),
		asm.LoadMapPtr(asm.R1, m.FD()),
		asm.Mov.Reg(asm.R2, asm.RFP),
		asm.Add.Imm(asm.R2, -4),
		asm.FnMapLookupElem.Call(),
		asm.JEq.Imm(asm.R0, 0, "out"),
		asm.Mov.Imm(asm.R1, 1),
		asm.StoreXAdd(asm.R0, asm.R1, asm.DWord),
		// 1 番に pid_tgid
		asm.StoreImm(asm.RFP, -4, 1, asm.Word),
		asm.StoreMem(asm.RFP, -16, asm.R6, asm.DWord),
		asm.LoadMapPtr(asm.R1, m.FD()),
		asm.Mov.Reg(asm.R2, asm.RFP),
		asm.Add.Imm(asm.R2, -4),
		asm.Mov.Reg(asm.R3, asm.RFP),
		asm.Add.Imm(asm.R3, -16),
		asm.Mov.Imm(asm.R4, 0),
		asm.FnMapUpdateElem.Call(),
	}
	var rm *ebpf.Map
	if *regs {
		o, err := regsOffsets()
		if err != nil {
			fail("regs", err)
		}
		rm, err = ebpf.NewMap(&ebpf.MapSpec{Type: ebpf.Array, KeySize: 4, ValueSize: 8 * regsWords, MaxEntries: 1})
		if err != nil {
			fail("map_create", err)
		}
		defer rm.Close()
		insns = append(insns, regsInsns(rm, o, int32(*genOff))...)
	}
	insns = append(insns, asm.Mov.Imm(asm.R0, 0).WithSymbol("out"), asm.Return())
	prog, err := ebpf.NewProgram(&ebpf.ProgramSpec{Type: ebpf.Kprobe, License: "GPL", Instructions: insns})
	if err != nil {
		fail("prog_load", err)
	}
	defer prog.Close()

	if *tracefs != "" {
		r.Env["attach_path"] = "tracefs"
		t, step, err := attachTracefs(*tracefs, *bin, *sym, *pid, prog)
		if err != nil {
			fail(step, err)
		}
		defer t.close()
	} else {
		r.Env["attach_path"] = "perf_uprobe_pmu"
		ex, err := link.OpenExecutable(*bin)
		if err != nil {
			fail("open_executable", err)
		}
		l, err := ex.Uprobe(*sym, prog, &link.UprobeOptions{PID: *pid})
		if err != nil {
			fail("attach", err)
		}
		defer l.Close()
	}
	time.Sleep(*dur)

	var hits, pt uint64
	if err := m.Lookup(uint32(0), &hits); err != nil {
		r.Step, r.Err = "map_read", err.Error()
	}
	_ = m.Lookup(uint32(1), &pt)
	r.Hits = hits
	r.KernelTGID = pt >> 32
	if *pid != 0 && hits > 0 {
		r.PIDNamespaceGap = int(r.KernelTGID) != *pid
	}
	if rm != nil && hits > 0 {
		rg, err := readRegs(rm, *bin)
		if err != nil {
			r.Step, r.Err = "regs_read", err.Error()
		}
		r.Regs = rg
	}
	out(r)
}

func out(r result) {
	b, _ := json.Marshal(r)
	fmt.Println(string(b))
}
