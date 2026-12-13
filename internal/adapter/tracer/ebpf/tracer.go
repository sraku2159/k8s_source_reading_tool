//go:build linux

package ebpf

import (
	"context"
	"debug/buildinfo"
	"debug/elf"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/sourcepath"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/uprobe"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// defaultEventBuffer は1つの取り付けで溜めるイベントの数の既定（Config.EventBuffer）。溢れたイベントは捨て、
// その数を Lost のイベントで知らせる（Delve の実装と同じ）。
const defaultEventBuffer = 4096

// Config は Tracer の設定。ゼロの値で使える。
type Config struct {
	// EventBuffer は、読まれずに溜めるイベントの数。0 なら defaultEventBuffer。
	EventBuffer int
	// Method は uprobe の付け方。既定（uprobe.Auto）は PMU で付け、権限で断られたら tracefs で付ける。
	Method uprobe.Method
}

// Tracer は port.Tracer の eBPF の実装。root か、CAP_BPF と CAP_PERFMON（Linux 6.16 以降の PMU の uprobe は
// CAP_SYS_ADMIN、tracefs で付けるときは tracefs への書き込み）が要る。
type Tracer struct {
	cfg   Config
	clean sync.Once
}

var _ port.Tracer = (*Tracer)(nil)

// NewTracer は Tracer を返す。作るだけではカーネルに何も読み込まない。
func NewTracer(cfg Config) *Tracer { return &Tracer{cfg: cfg} }

// Attach は port.Tracer を満たす。p.BinaryPath が空なら /proc/<pid>/exe を使う。PID は、このプロセスから見た
// PID 名前空間の値として扱う（取り付けるのは箱の中のエージェント。docs/decisions/0006-runtime-topology.md）。
func (t *Tracer) Attach(ctx context.Context, p domain.Process) (port.TraceSession, error) {
	if p.PID <= 0 || unix.Kill(p.PID, 0) == unix.ESRCH {
		return nil, fmt.Errorf("ebpf: process %d: %w", p.PID, domain.ErrNotFound)
	}
	// 前に落ちたこのツールのプロセスが tracefs に残した uprobe を、最初の取り付けの前に1回だけ消す。
	t.clean.Do(func() { _ = uprobe.CleanTracefs() })

	path := binaryPath(p)
	bin, err := binfo.Open(path)
	if err != nil {
		return nil, fmt.Errorf("ebpf: read the debug information of process %d: %w", p.PID, err)
	}
	// binfo.Open は読むあいだに一時的に大きく割り当てる（-N -l の kube-apiserver で合計約 890MB、残るのは約 260MB）。
	// 箱の中のエージェントの RSS を抑えるため、読み終えたら使い終わった分を OS に返す（#204。kube-apiserver で
	// 開いた直後の VmRSS が約 479MB から約 287MB になった）。GC が1回走るが、取り付けごとに1回だけ。
	debug.FreeOSMemory()
	bias, err := loadBias(p.PID, path)
	if err != nil {
		bin.Close()
		return nil, err
	}
	objs, err := uprobe.Load()
	if err != nil {
		bin.Close()
		return nil, fmt.Errorf("ebpf: %w", withReason(err))
	}
	buffer := t.cfg.EventBuffer
	if buffer <= 0 {
		buffer = defaultEventBuffer
	}
	s := &session{
		process: p,
		path:    path,
		bin:     bin,
		objs:    objs,
		how:     t.cfg.Method,
		root:    sourceRoot(bin, path),
		bias:    bias,
		clock:   monotonicToWall(),
		events:  make(chan domain.Event, buffer),
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
		slots:   map[uint64][]uint32{},
		links:   map[uint64]io.Closer{},
	}
	go s.run()
	return s, nil
}

// binaryPath は、p のバイナリのパスを返す。BinaryPath が空なら /proc/<pid>/exe。
func binaryPath(p domain.Process) string {
	if p.BinaryPath != "" {
		return p.BinaryPath
	}
	return fmt.Sprintf("/proc/%d/exe", p.PID)
}

// sourceRoot は、デバッグ情報のパスを相対パスに直すときのルートを、main.main のファイルから推し量る
// （sourcepath.Root。Delve の実装と同じ決め方）。
func sourceRoot(bin *binfo.Binary, path string) string {
	fs, err := bin.Funcs("main.main")
	if err != nil {
		return ""
	}
	fr, ok := bin.PCToFrame(fs[0].Entry)
	if !ok {
		return ""
	}
	info, _ := buildinfo.ReadFile(path)
	return sourcepath.Root(fr.File, info)
}

// loadBias は、プロセスがバイナリを読み込んだ番地と、バイナリの番地の差を返す。位置に依存しないビルド（PIE）で
// なければ 0。PIE なら、/proc/<pid>/maps でファイルの先頭を写した番地から求める。
func loadBias(pid int, path string) (uint64, error) {
	f, err := elf.Open(path)
	if err != nil {
		return 0, fmt.Errorf("ebpf: open %s: %w", path, err)
	}
	defer f.Close()
	if f.Type != elf.ET_DYN {
		return 0, nil
	}
	first := firstLoad(f.Progs)
	if first == nil {
		return 0, fmt.Errorf("ebpf: %s has no loadable segment", path)
	}
	exe, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
	if err != nil {
		return 0, fmt.Errorf("ebpf: process %d: %w", pid, err)
	}
	maps, err := os.ReadFile(fmt.Sprintf("/proc/%d/maps", pid))
	if err != nil {
		return 0, fmt.Errorf("ebpf: process %d: %w", pid, err)
	}
	if bias, ok := biasFromMaps(string(maps), exe, first); ok {
		return bias, nil
	}
	return 0, fmt.Errorf("ebpf: %s is not mapped in process %d", exe, pid)
}

// firstLoad は、読み込まれるセグメント（PT_LOAD）のうち最初のものを返す。なければ nil。
func firstLoad(progs []*elf.Prog) *elf.Prog {
	for _, p := range progs {
		if p.Type == elf.PT_LOAD {
			return p
		}
	}
	return nil
}

// biasFromMaps は、/proc/<pid>/maps の中身 maps から、ファイル exe の最初の PT_LOAD（first）を写した行を探し、
// 読み込んだ番地とバイナリの番地の差を返す。見つからなければ false。
func biasFromMaps(maps, exe string, first *elf.Prog) (uint64, bool) {
	align := first.Align - 1
	for _, line := range strings.Split(maps, "\n") {
		// 例: 55d0c8a00000-55d0c8a5c000 r--p 00000000 08:01 1234 /usr/bin/target
		fields := strings.Fields(line)
		if len(fields) < 6 || fields[5] != exe {
			continue
		}
		start, err1 := strconv.ParseUint(strings.SplitN(fields[0], "-", 2)[0], 16, 64)
		off, err2 := strconv.ParseUint(fields[2], 16, 64)
		if err1 != nil || err2 != nil || off != first.Off&^align {
			continue
		}
		return start - (first.Vaddr &^ align), true
	}
	return 0, false
}

// monotonicToWall は、CLOCK_MONOTONIC のナノ秒（bpf_ktime_get_ns）に足すと壁時計のナノ秒になる差を返す。
func monotonicToWall() int64 {
	var ts unix.Timespec
	_ = unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts)
	return time.Now().UnixNano() - ts.Nano()
}
