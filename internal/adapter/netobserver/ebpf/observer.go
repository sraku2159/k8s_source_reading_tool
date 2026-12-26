//go:build linux

package ebpf

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/link"
	"github.com/cilium/ebpf/ringbuf"
	"github.com/cilium/ebpf/rlimit"
	"golang.org/x/sys/unix"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/lossy"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

//go:embed natwatch_bpfel.o
var natwatchObj []byte

const (
	// DefaultBuffer は、Config.Buffer が0のときの、読まれていない観測を溜める数。
	DefaultBuffer = 1024
	// natPriority は、DNAT（NF_IP_PRI_NAT_DST = -100）のすぐあとの優先度。
	natPriority = -99
	// pollInterval は、ring buffer の読み手が、カーネルが送れなかった数と Detach を見に行く間隔。
	pollInterval = 100 * time.Millisecond
)

// Config は Observer の設定。
type Config struct {
	// Components は、このプロセスの network namespace を使うコンポーネント。ほかのコンポーネントへの Attach は
	// domain.ErrNotFound になる。
	Components []domain.ComponentName
	// Buffer は、1つのアタッチで読まれていない観測を溜める数。0 なら DefaultBuffer。
	Buffer int
}

// Observer は port.NetObserver を満たす。作るだけではカーネルに何も読み込まない。
type Observer struct {
	components []domain.ComponentName
	buffer     int
}

var _ port.NetObserver = (*Observer)(nil)

// New は cfg の Observer を返す。
func New(cfg Config) *Observer {
	buffer := cfg.Buffer
	if buffer <= 0 {
		buffer = DefaultBuffer
	}
	return &Observer{components: slices.Clone(cfg.Components), buffer: buffer}
}

// Attach は port.NetObserver を満たす。このプロセスの network namespace の PREROUTING と LOCAL_OUT のフックに
// プログラムを置く。
func (o *Observer) Attach(_ context.Context, component domain.ComponentName) (port.NetSession, error) {
	if !slices.Contains(o.components, component) {
		return nil, fmt.Errorf("netobserver ebpf: component %q: %w", component, domain.ErrNotFound)
	}
	objs, err := load()
	if err != nil {
		return nil, withReason(err)
	}
	s := &session{
		component: component,
		objs:      objs,
		clock:     clock{offset: monotonicToWall()},
		events:    make(chan domain.NetEvent, o.buffer),
		stop:      make(chan struct{}),
		done:      make(chan struct{}),
	}
	s.out = lossy.New(s.events, s.lostEvent, weight)
	go s.run()
	return s, nil
}

// objects は、読み込んだプログラムと、フックへのアタッチと、ring buffer の読み手。
type objects struct {
	coll   *ebpf.Collection
	links  []link.Link
	reader *ringbuf.Reader
}

func load() (*objects, error) {
	_ = rlimit.RemoveMemlock() // 5.11 より前のカーネルのため。失敗しても読み込みで分かる
	spec, err := ebpf.LoadCollectionSpecFromReader(bytes.NewReader(natwatchObj))
	if err != nil {
		return nil, fmt.Errorf("netobserver ebpf: load spec: %w", err)
	}
	coll, err := ebpf.NewCollection(spec)
	if err != nil {
		return nil, fmt.Errorf("netobserver ebpf: load program: %w", err)
	}
	o := &objects{coll: coll}
	for _, hook := range []link.NetfilterInetHook{link.NetfilterInetPreRouting, link.NetfilterInetLocalOut} {
		l, err := link.AttachNetfilter(link.NetfilterOptions{
			Program:        coll.Programs["on_hook"],
			ProtocolFamily: link.NetfilterProtoIPv4,
			Hook:           hook,
			Priority:       natPriority,
		})
		if err != nil {
			o.close()
			return nil, fmt.Errorf("netobserver ebpf: attach netfilter hook %d: %w", hook, err)
		}
		o.links = append(o.links, l)
	}
	if o.reader, err = ringbuf.NewReader(coll.Maps["events"]); err != nil {
		o.close()
		return nil, fmt.Errorf("netobserver ebpf: ring buffer: %w", err)
	}
	return o, nil
}

// unhook はフックから外す。外したあとは新しい記録が来ない。
func (o *objects) unhook() error {
	var errs []error
	for _, l := range o.links {
		errs = append(errs, l.Close())
	}
	o.links = nil
	return errors.Join(errs...)
}

func (o *objects) close() error {
	errs := []error{o.unhook()}
	if o.reader != nil {
		errs = append(errs, o.reader.Close())
	}
	o.coll.Close()
	return errors.Join(errs...)
}

// lost は、カーネルが ring buffer に書けずに数えた数。
func (o *objects) lost() (uint64, error) {
	var n uint64
	err := o.coll.Maps["lost"].Lookup(uint32(0), &n)
	return n, err
}

type session struct {
	component domain.ComponentName
	objs      *objects
	events    chan domain.NetEvent
	stop      chan struct{}
	done      chan struct{}

	// run の goroutine だけが触る。
	clock    clock
	out      *lossy.Sender[domain.NetEvent]
	kernLost uint64

	mu       sync.Mutex
	detached bool
}

func (s *session) Events() <-chan domain.NetEvent { return s.events }

// Detach は port.NetSession を満たす。フックから外し、ring buffer に残った記録を流してから Events を閉じる。
func (s *session) Detach(context.Context) error {
	s.mu.Lock()
	if s.detached {
		s.mu.Unlock()
		return nil
	}
	s.detached = true
	s.mu.Unlock()
	err := s.objs.unhook()
	close(s.stop)
	<-s.done
	if cerr := s.objs.close(); cerr != nil && err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("netobserver ebpf: detach: %w", err)
	}
	return nil
}

// run は、Detach まで ring buffer の記録を観測にして送る。Detach のあとは、残った記録を読み切ってから終わる。
func (s *session) run() {
	defer close(s.done)
	defer close(s.events)
	defer s.out.Flush()
	for {
		stopping := false
		select {
		case <-s.stop:
			stopping = true
			s.objs.reader.SetDeadline(time.Now())
		default:
			s.objs.reader.SetDeadline(time.Now().Add(pollInterval))
		}
		rec, err := s.objs.reader.Read()
		s.pollLost()
		switch {
		case errors.Is(err, os.ErrDeadlineExceeded):
			if stopping {
				return
			}
			continue
		case errors.Is(err, ringbuf.ErrClosed), errors.Is(err, io.EOF):
			return
		case err != nil:
			// 読めなかった記録は1件の観測として数え、捨てる。
			s.out.Drop(1)
			continue
		}
		s.handle(rec.RawSample)
	}
}

// handle は1件の記録を観測にして送る。形の合わない記録は捨てた数に数える。TCP、UDP、SCTP 以外の接続は流さない。
func (s *session) handle(raw []byte) {
	r, err := decodeRecord(raw)
	if err != nil {
		s.out.Drop(1)
		return
	}
	if e, ok := netEvent(s.component, &s.clock, r); ok {
		s.out.Send(e)
	}
}

// pollLost は、カーネルが ring buffer に書けずに数えた数の増えた分を、捨てた数に足す。
func (s *session) pollLost() {
	n, err := s.objs.lost()
	if err != nil || n <= s.kernLost {
		return
	}
	s.out.Drop(int(n - s.kernLost))
	s.kernLost = n
}

func (s *session) lostEvent(n int) domain.NetEvent {
	return domain.NetEvent{Lost: &domain.LostEvents{Component: s.component, Time: s.clock.wall(monotonicNow()), Count: n}}
}

// weight は、観測が何件分かを返す（捨てた数の知らせなら、その数）。
func weight(e domain.NetEvent) int {
	if e.Lost != nil {
		return e.Lost.Count
	}
	return 1
}

// monotonicToWall は、CLOCK_MONOTONIC のナノ秒（bpf_ktime_get_ns）に足すと壁時計のナノ秒になる差を返す
// （tracer/ebpf と同じ直し方）。
func monotonicToWall() int64 {
	return time.Now().UnixNano() - int64(monotonicNow())
}

func monotonicNow() uint64 {
	var ts unix.Timespec
	_ = unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts)
	return uint64(ts.Nano())
}

// withReason は、読み込みとアタッチの権限のエラーに domain.ErrTracingPermission を足して包む。
func withReason(err error) error {
	if errors.Is(err, unix.EACCES) || errors.Is(err, unix.EPERM) {
		return fmt.Errorf("%w (%w)", err, domain.ErrTracingPermission)
	}
	return err
}
