package main

// tracefs の uprobe_events で uprobe を作り、BPF をその tracepoint の perf event に付ける道。
// Linux 6.16 からは perf の uprobe の PMU が CAP_SYS_ADMIN を求めるので、それを使わずに付けられるかを試す。

import (
	"debug/elf"
	"fmt"
	"os"
	"strconv"
	"strings"
	"unsafe"

	"github.com/cilium/ebpf"
	"golang.org/x/sys/unix"
)

// fileOffset は、記号の仮想番地をファイルの中の位置に直す（uprobe_events はファイルの位置を取る）。
func fileOffset(bin, sym string) (uint64, error) {
	f, err := elf.Open(bin)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	syms, err := f.Symbols()
	if err != nil {
		return 0, err
	}
	for _, s := range syms {
		if s.Name != sym {
			continue
		}
		for _, p := range f.Progs {
			if p.Type == elf.PT_LOAD && p.Flags&elf.PF_X != 0 && s.Value >= p.Vaddr && s.Value < p.Vaddr+p.Memsz {
				return s.Value - p.Vaddr + p.Off, nil
			}
		}
	}
	return 0, fmt.Errorf("symbol %s not found", sym)
}

type tracefsProbe struct {
	root, event string
	fd          int
}

func attachTracefs(root, bin, sym string, pid int, prog *ebpf.Program) (*tracefsProbe, string, error) {
	off, err := fileOffset(bin, sym)
	if err != nil {
		return nil, "file_offset", err
	}
	event := fmt.Sprintf("kaidoku_probecheck/p%d", os.Getpid())
	f, err := os.OpenFile(root+"/uprobe_events", os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return nil, "tracefs_open_uprobe_events", err
	}
	_, err = fmt.Fprintf(f, "p:%s %s:0x%x\n", event, bin, off)
	f.Close()
	if err != nil {
		return nil, "tracefs_write_uprobe_events", err
	}
	t := &tracefsProbe{root: root, event: event, fd: -1}
	idb, err := os.ReadFile(root + "/events/" + event + "/id")
	if err != nil {
		t.close()
		return nil, "tracefs_read_id", err
	}
	id, _ := strconv.ParseUint(strings.TrimSpace(string(idb)), 10, 64)
	attr := unix.PerfEventAttr{Type: unix.PERF_TYPE_TRACEPOINT, Config: id, Sample: 1, Wakeup: 1}
	attr.Size = uint32(unsafe.Sizeof(attr))
	cpu := -1
	p := pid
	if p == 0 {
		p, cpu = -1, 0 // pid を決めないときは CPU ごとに要るが、確かめるだけなので CPU 0 だけ
	}
	fd, err := unix.PerfEventOpen(&attr, p, cpu, -1, unix.PERF_FLAG_FD_CLOEXEC)
	if err != nil {
		t.close()
		return nil, "perf_event_open_tracepoint", err
	}
	t.fd = fd
	if err := unix.IoctlSetInt(fd, unix.PERF_EVENT_IOC_SET_BPF, prog.FD()); err != nil {
		t.close()
		return nil, "ioc_set_bpf", err
	}
	if err := unix.IoctlSetInt(fd, unix.PERF_EVENT_IOC_ENABLE, 0); err != nil {
		t.close()
		return nil, "ioc_enable", err
	}
	return t, "", nil
}

func (t *tracefsProbe) close() {
	if t.fd >= 0 {
		unix.Close(t.fd)
	}
	if f, err := os.OpenFile(t.root+"/uprobe_events", os.O_WRONLY|os.O_APPEND, 0); err == nil {
		fmt.Fprintf(f, "-:%s\n", t.event)
		f.Close()
	}
}
