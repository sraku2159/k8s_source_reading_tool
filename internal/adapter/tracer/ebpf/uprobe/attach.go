//go:build linux

package uprobe

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"unsafe"

	"github.com/cilium/ebpf/link"
	"golang.org/x/sys/unix"
)

// Method は uprobe の付け方。
type Method int

const (
	// Auto は perf の uprobe の PMU で付け、権限で断られたら tracefs で付ける。
	Auto Method = iota
	// PMU は perf の uprobe の PMU（cilium/ebpf の link.Uprobe）だけを使う。Linux 6.16 からは CAP_SYS_ADMIN が要る。
	PMU
	// Tracefs は tracefs の uprobe_events で uprobe を作り、その tracepoint の perf event にプログラムを付ける。
	// CAP_BPF、CAP_PERFMON と、書き込める tracefs で付く（実験 0011）。
	Tracefs
)

// tracefsGroup は、tracefs に作る uprobe の名前の前につける。名前は kaidoku_<自分の PID>/p<番号>。
const tracefsGroup = "kaidoku_"

// Attach は、バイナリ bin のファイルの位置 off に、プロセス pid（ホストの名前空間の値）だけで動く uprobe を付ける。
// 返した Closer で外す。
func (o *Objects) Attach(bin string, off uint64, pid int, how Method) (io.Closer, error) {
	if how != Tracefs {
		ex, err := link.OpenExecutable(bin)
		if err != nil {
			return nil, fmt.Errorf("uprobe: %w", err)
		}
		l, err := ex.Uprobe("kaidoku", o.prog, &link.UprobeOptions{Address: off, PID: pid})
		if err == nil || how == PMU || !(errors.Is(err, unix.EACCES) || errors.Is(err, unix.EPERM)) {
			return l, err
		}
	}
	return o.attachTracefs(bin, off, pid)
}

var tracefsSeq atomic.Uint64

type tracefsProbe struct {
	root, event string
	fd          int
}

func (o *Objects) attachTracefs(bin string, off uint64, pid int) (io.Closer, error) {
	root, err := tracefsRoot()
	if err != nil {
		return nil, err
	}
	event := fmt.Sprintf("%s%d/p%d", tracefsGroup, os.Getpid(), tracefsSeq.Add(1))
	if err := writeUprobeEvents(root, fmt.Sprintf("p:%s %s:0x%x", event, bin, off)); err != nil {
		return nil, fmt.Errorf("uprobe: tracefs: %w", err)
	}
	t := &tracefsProbe{root: root, event: event, fd: -1}
	id, err := os.ReadFile(root + "/events/" + event + "/id")
	if err != nil {
		t.Close()
		return nil, fmt.Errorf("uprobe: tracefs: %w", err)
	}
	n, err := strconv.ParseUint(strings.TrimSpace(string(id)), 10, 64)
	if err != nil {
		t.Close()
		return nil, fmt.Errorf("uprobe: tracefs event id %q: %w", id, err)
	}
	attr := unix.PerfEventAttr{Type: unix.PERF_TYPE_TRACEPOINT, Config: n, Sample: 1, Wakeup: 1}
	attr.Size = uint32(unsafe.Sizeof(attr))
	if t.fd, err = unix.PerfEventOpen(&attr, pid, -1, -1, unix.PERF_FLAG_FD_CLOEXEC); err != nil {
		t.fd = -1
		t.Close()
		return nil, fmt.Errorf("uprobe: perf_event_open: %w", err)
	}
	if err := unix.IoctlSetInt(t.fd, unix.PERF_EVENT_IOC_SET_BPF, o.prog.FD()); err != nil {
		t.Close()
		return nil, fmt.Errorf("uprobe: attach program: %w", err)
	}
	if err := unix.IoctlSetInt(t.fd, unix.PERF_EVENT_IOC_ENABLE, 0); err != nil {
		t.Close()
		return nil, fmt.Errorf("uprobe: enable: %w", err)
	}
	return t, nil
}

// Close は perf event を閉じてから、tracefs の uprobe を消す。
func (t *tracefsProbe) Close() error {
	if t.fd >= 0 {
		unix.Close(t.fd)
		t.fd = -1
	}
	return writeUprobeEvents(t.root, "-:"+t.event)
}

func tracefsRoot() (string, error) {
	for _, root := range []string{"/sys/kernel/tracing", "/sys/kernel/debug/tracing"} {
		if _, err := os.Stat(root + "/uprobe_events"); err == nil {
			return root, nil
		}
	}
	return "", ErrNoTracefs
}

// ErrNoTracefs は、tracefs（uprobe_events）が見つからないことを表す。
var ErrNoTracefs = errors.New("uprobe: no tracefs (mount it at /sys/kernel/tracing)")

func writeUprobeEvents(root, line string) error {
	f, err := os.OpenFile(root+"/uprobe_events", os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(f, line)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// CleanTracefs は、終わったプロセスが tracefs に残した uprobe（kaidoku_<PID> のグループで、その PID のプロセスが
// もうないもの）を消す。tracefs がなければ何もしない。
func CleanTracefs() error {
	root, err := tracefsRoot()
	if err != nil {
		return nil
	}
	f, err := os.Open(root + "/uprobe_events")
	if err != nil {
		return err
	}
	var stale []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		// 例: p:kaidoku_1234/p1 /path/to/bin:0x0000000000001000
		name, _, _ := strings.Cut(strings.TrimPrefix(sc.Text(), "p:"), " ")
		group, _, ok := strings.Cut(name, "/")
		pid, err := strconv.Atoi(strings.TrimPrefix(group, tracefsGroup))
		if !ok || !strings.HasPrefix(group, tracefsGroup) || err != nil {
			continue
		}
		if unix.Kill(pid, 0) == unix.ESRCH {
			stale = append(stale, name)
		}
	}
	f.Close()
	for _, name := range stale {
		if err := writeUprobeEvents(root, "-:"+name); err != nil {
			return err
		}
	}
	return sc.Err()
}
