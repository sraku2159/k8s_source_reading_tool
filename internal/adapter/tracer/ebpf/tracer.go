//go:build linux

package ebpf

import (
	"context"
	"debug/buildinfo"
	"fmt"
	"io"
	"runtime"
	"runtime/debug"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/loadbias"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/lossy"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/sourcepath"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/uprobe"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// defaultEventBuffer は1つのアタッチで溜めるイベントの数のデフォルト（Config.EventBuffer）。溢れたイベントは捨て、
// その数を Lost で知らせる（Delve の実装と同じ）。
const defaultEventBuffer = 4096

// Config は Tracer の設定。ゼロの値で使える。
type Config struct {
	// EventBuffer は、読まれずに溜めるイベントの数。0 なら defaultEventBuffer。
	EventBuffer int
	// Method は uprobe の付け方。デフォルト（uprobe.Auto）は PMU で付け、権限で断られたら tracefs で付ける。
	Method uprobe.Method
	// DecodeWorkers は、1つのアタッチで記録をイベントに直す goroutine の数。0 なら defaultDecodeWorkers。
	DecodeWorkers int
	// Binaries は、対象のバイナリの読み方。nil なら組み込みの読み方。
	Binaries binfo.Opener
}

// defaultDecodeWorkers は Config.DecodeWorkers のデフォルト。CPU の半分（少なくとも1つ）にし、残りを対象のコンポーネントに
// 残す。
func defaultDecodeWorkers() int { return max(1, runtime.GOMAXPROCS(0)/2) }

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
// PID 名前空間の値として扱う（アタッチするのはコンテナの中のエージェント。docs/decisions/0006-runtime-topology.md）。
func (t *Tracer) Attach(ctx context.Context, p domain.Process) (port.TraceSession, error) {
	if p.PID <= 0 || unix.Kill(p.PID, 0) == unix.ESRCH {
		return nil, fmt.Errorf("ebpf: process %d: %w", p.PID, domain.ErrNotFound)
	}
	// 前に落ちたこのツールのプロセスが tracefs に残した uprobe を、最初のアタッチの前に1回だけ消す。
	t.clean.Do(func() { _ = uprobe.CleanTracefs() })

	path := binaryPath(p)
	bin, err := t.cfg.Binaries.Open(path)
	if err != nil {
		return nil, fmt.Errorf("ebpf: read the debug information of process %d: %w", p.PID, err)
	}
	// binfo.Open は読むあいだに一時的に大きく割り当てる（-N -l の kube-apiserver で合計約 890MB、残るのは約 260MB）。
	// コンテナの中のエージェントの RSS を抑えるため、読み終えたら使い終わった分を OS に返す（#204。kube-apiserver で
	// 開いた直後の VmRSS が約 479MB から約 287MB になった）。GC が1回走るが、アタッチごとに1回だけ。
	debug.FreeOSMemory()
	bias, err := loadbias.Of(p.PID, path)
	if err != nil {
		bin.Close()
		return nil, err
	}
	objs, err := uprobe.Load()
	if err != nil {
		bin.Close()
		return nil, fmt.Errorf("ebpf: %w", withReason(err))
	}
	spaces, mem := classifier(bin, p.PID, bias)
	buffer := t.cfg.EventBuffer
	if buffer <= 0 {
		buffer = defaultEventBuffer
	}
	workers := t.cfg.DecodeWorkers
	if workers <= 0 {
		workers = defaultDecodeWorkers()
	}
	s := &session{
		process: p,
		path:    path,
		bin:     bin,
		objs:    objs,
		how:     t.cfg.Method,
		tree:    sourceTree(bin, path),
		bias:    bias,
		spaces:  spaces,
		mem:     mem,
		clock:   monotonicToWall(),
		events:  make(chan domain.TracerEvent, buffer),
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
		slots:   map[uint64][]uint32{},
		links:   map[uint64]io.Closer{},

		decodeWorkers: workers,
	}
	s.out = lossy.ForTracer(s.events, p.Component, time.Now)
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

// sourceTree は、デバッグ情報のパスとリポジトリからの相対パスの対応を、main.main のファイルから作る
// （sourcepath.NewTree。Delve の実装と同じ決め方）。
func sourceTree(bin *binfo.Binary, path string) sourcepath.Tree {
	fs, err := bin.Funcs("main.main")
	if err != nil {
		return sourcepath.Tree{}
	}
	fr, ok := bin.PCToFrame(fs[0].Entry)
	if !ok {
		return sourcepath.Tree{}
	}
	info, _ := buildinfo.ReadFile(path)
	return sourcepath.NewTree(fr.File, info)
}

// monotonicToWall は、CLOCK_MONOTONIC のナノ秒（bpf_ktime_get_ns）に足すと壁時計のナノ秒になる差を返す。
func monotonicToWall() int64 {
	var ts unix.Timespec
	_ = unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts)
	return time.Now().UnixNano() - ts.Nano()
}
