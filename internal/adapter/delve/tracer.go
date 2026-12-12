// Package delve は、Delve（https://github.com/go-delve/delve）で動いているプロセスを追う実装。
// port.Tracer（止めずに観測する tracepoint）を実装する。Delve の Go のパッケージに依存するのはこのパッケージだけにする
// （docs/decisions/0001 の「決めたこと」の8）。
//
// Delve とは JSON-RPC（service/rpc2）で話す（docs/decisions/0005 の「決めたこと」の3）。クライアントは go.mod の
// 1つの版で、対象の Go の版から選んだ版の dlv と話す。版ごとの互換性は、build tag で分けた契約テストで確かめる
// （contract_delve_test.go）。
package delve

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/go-delve/delve/service/api"
	"github.com/go-delve/delve/service/rpc2"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

const (
	// defaultEventBuffer は1つの取り付けで溜めるイベントの数の既定（Config.EventBuffer）。
	// 溢れたイベントは捨て、その数を Lost のイベントで知らせる。待つと、イベントを読む側が遅いだけで
	// 対象が tracepoint で止まったままになるため。
	defaultEventBuffer = 4096
	// stackDepth は、イベントに載せるスタックのフレームの数の上限。
	stackDepth = 32
	// haltRetry は、Halt が Continue の合間に届いて効かなかったときに、もう一度 Halt するまでの時間。
	haltRetry = 100 * time.Millisecond
)

// loadConfig は、tracepoint で読む値の深さ。命中ごとの負荷を抑えるため浅くする（docs/experiments/0004 の案A）。
var loadConfig = api.LoadConfig{FollowPointers: true, MaxVariableRecurse: 1, MaxStringLen: 128, MaxArrayValues: 16, MaxStructFields: -1}

// Tracer は port.Tracer の Delve の実装。
type Tracer struct {
	cfg Config
}

var _ port.Tracer = (*Tracer)(nil)

// NewTracer は Tracer を返す。
func NewTracer(cfg Config) *Tracer { return &Tracer{cfg: cfg} }

// Attach は port.Tracer を満たす。対象の Go の版に合う版の dlv を取り付ける。
func (t *Tracer) Attach(ctx context.Context, p domain.Process) (port.TraceSession, error) {
	srv, err := startServer(ctx, t.cfg, p)
	if err != nil {
		return nil, err
	}
	s := &session{
		srv:     srv,
		process: p,
		events:  make(chan domain.Event, t.cfg.withDefaults().EventBuffer),
		ops:     make(chan *op, 1),
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
		probes:  map[int]domain.Probe{},
	}
	if locs, _, err := srv.client.FindLocation(api.EvalScope{GoroutineID: -1}, "main.main", false, nil); err == nil && len(locs) > 0 {
		s.root = sourceRoot(locs[0].File, srv.info)
	}
	go s.run()
	return s, nil
}

// op は、止めてから行う観測する箇所の置き換え。run が apply して err を書いてから done を閉じる。
type op struct {
	probes []domain.Probe
	err    error
	done   chan struct{}
}

// session は port.TraceSession を満たす。
//
// run の goroutine だけが dlv に Continue を送り、対象が止まっているあいだに置き換え（op）を行う。
// tracepoint で止まるたびに Continue が戻るので、イベントを作ってすぐに Continue し直す。
// ほかの goroutine は、op を置いてから Halt を送り、run の Continue を戻させる。
type session struct {
	srv     *server
	process domain.Process
	root    string
	events  chan domain.Event
	// lost は、溢れて捨て、まだ Lost のイベントで知らせていない数。run の goroutine だけが触る。
	lost int

	// mu は SetProbes と Detach を1つずつにする。
	mu       sync.Mutex
	detached bool
	ops      chan *op
	// stop は Detach が閉じ、run に終わるよう伝える。
	stop chan struct{}
	// done は run が終わると閉じる。runErr と targetExited は done が閉じたあとに読む。
	done         chan struct{}
	runErr       error
	targetExited bool

	// probes は Delve のブレークポイントの ID から観測する箇所を引く。run の goroutine だけが触る。
	probes map[int]domain.Probe
}

// SetProbes は port.TraceSession を満たす。ほかのコンポーネントの観測する箇所は無視する。
// 途中で失敗したときは、観測する箇所を空にしてエラーを返す。ctx が先に終わったとき、run が受け取る前なら
// 置き換えを取り下げ、受け取ったあとなら置き換えはそのまま行われる。
func (s *session) SetProbes(ctx context.Context, probes []domain.Probe) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.detached {
		return fmt.Errorf("delve: session is detached: %w", domain.ErrNotReady)
	}
	o := &op{probes: slices.Clone(probes), done: make(chan struct{})}
	s.ops <- o // mu で1つずつにしていて、残った op は下で取り下げるので、空いている
	err := s.haltUntil(ctx, o.done, s.done)
	select {
	case <-o.done:
		return o.err
	default:
	}
	select {
	case <-s.ops: // run が受け取っていなければ取り下げる
	default:
	}
	if err != nil {
		return err
	}
	return s.ended()
}

// ended は、run が終わったあとの操作に返すエラー。done が閉じたあとに呼ぶ。
func (s *session) ended() error {
	err := s.runErr
	if err == nil {
		err = domain.ErrNotReady
	}
	return fmt.Errorf("delve: tracing of process %d ended: %w", s.process.PID, err)
}

// haltUntil は、a か b が閉じるまで Halt を送り、run の Continue を戻させる。Halt は対象が止まるまで戻らない。
// Halt が Continue の合間に届くと Delve は次の Continue の始めにそれを捨てるので、効くまで送り直す。
// 効かずに止まった Continue は、run がそのまま Continue し直す。
func (s *session) haltUntil(ctx context.Context, a, b <-chan struct{}) error {
	for {
		_, _ = s.srv.client.Halt()
		select {
		case <-a:
			return nil
		case <-b:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(haltRetry):
		}
	}
}

// Events は port.TraceSession を満たす。
func (s *session) Events() <-chan domain.Event { return s.events }

// Detach は port.TraceSession を満たす。tracepoint をすべて外して取り外し、対象を動かし続ける。
// ソケットのディレクトリも消す。2回目以降は何もせずに nil を返す。
func (s *session) Detach(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.detached {
		return nil
	}
	s.detached = true
	close(s.stop)
	haltErr := s.haltUntil(ctx, s.done, nil)
	err := s.srv.close(ctx)
	<-s.done // 接続を閉じたので、run の Continue も戻る
	if s.targetExited {
		// 対象が先に終わっていれば、取り外しの失敗は問わない。
		return nil
	}
	if err == nil {
		err = haltErr
	}
	return err
}

// run は、Detach か対象の終わりまで、対象を動かしながら tracepoint のイベントを送る。
func (s *session) run() {
	defer close(s.done)
	defer close(s.events)
	defer s.flushLost(true)
	for {
		for drained := false; !drained; {
			select {
			case <-s.stop:
				return
			case o := <-s.ops:
				o.err = s.apply(o.probes)
				close(o.done)
			default:
				drained = true
			}
		}
		var out rpc2.CommandOut
		if err := s.srv.client.CallAPI("Command", &api.DebuggerCommand{Name: api.Continue}, &out); err != nil {
			select {
			case <-s.stop: // Detach が接続を閉じた
			default:
				s.runErr = fmt.Errorf("delve: continue: %w", err)
			}
			return
		}
		if out.State.Exited {
			s.targetExited = true
			s.runErr = fmt.Errorf("delve: process %d exited with status %d", s.process.PID, out.State.ExitStatus)
			return
		}
		now := time.Now()
		for _, th := range out.State.Threads {
			if th.Breakpoint == nil || th.BreakpointInfo == nil {
				continue
			}
			if probe, ok := s.probes[th.Breakpoint.ID]; ok {
				s.emit(s.event(th, probe, now))
			}
		}
	}
}

// emit は e を送る。満杯なら捨てて数え、空きができたら次のイベントの前に Lost のイベントを送る
// （port.TraceSession.Events の決まり）。
func (s *session) emit(e domain.Event) {
	if !s.flushLost(false) {
		s.lost++
		return
	}
	select {
	case s.events <- e:
	default:
		s.lost++
	}
}

// flushLost は、捨てた数を Lost のイベントで送り、送れたら true を返す。force なら、満杯でも
// 古いイベントを1つずつ取り出して捨て、その分も数えて必ず送る（チャネルを閉じる前に使う）。
func (s *session) flushLost(force bool) bool {
	for s.lost > 0 {
		select {
		case s.events <- domain.Event{Component: s.process.Component, Time: time.Now(), Lost: s.lost}:
			s.lost = 0
			return true
		default:
			if !force {
				return false
			}
			select {
			case old := <-s.events:
				// 先に送った Lost のイベントを取り出したなら、その数ごと数え直す。
				s.lost += max(old.Lost, 1)
			default:
			}
		}
	}
	return true
}

// apply は、tracepoint をすべて外してから probes の tracepoint を置く。
func (s *session) apply(probes []domain.Probe) error {
	var firstErr error
	for id := range s.probes {
		if _, err := s.srv.client.ClearBreakpoint(id); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("delve: clear tracepoint %d: %w", id, err)
		}
		delete(s.probes, id)
	}
	if firstErr != nil {
		return firstErr
	}
	for _, p := range probes {
		if p.Component != s.process.Component {
			continue
		}
		exprs := make([]string, len(p.Extract))
		for i, x := range p.Extract {
			exprs[i] = x.Expr
		}
		cfg := loadConfig
		bp, err := s.srv.client.CreateBreakpoint(&api.Breakpoint{
			FunctionName: p.Function,
			Cond:         p.Condition,
			Tracepoint:   true,
			Goroutine:    true,
			Stacktrace:   stackDepth,
			Variables:    exprs,
			LoadArgs:     &cfg,
			LoadLocals:   &cfg,
		})
		if err != nil {
			_ = s.apply(nil)
			return fmt.Errorf("delve: set probe %q on %s: %w", p.ID, p.Function, err)
		}
		s.probes[bp.ID] = p
	}
	return nil
}

// event は、tracepoint で止まったスレッドからイベントを作る。DetailFull のときは、Continue し直す前に、
// スタックのすべてのフレームの引数とローカル変数を読む。
func (s *session) event(th *api.Thread, p domain.Probe, now time.Time) domain.Event {
	info := th.BreakpointInfo
	e := domain.Event{
		Probe:     p.ID,
		Component: s.process.Component,
		Function:  p.Function,
		Goroutine: domain.GoroutineID(th.GoroutineID),
		Time:      now,
		Stack:     convertFrames(s.root, info.Stacktrace),
		Values:    []domain.FrameValues{{Args: convertValues(info.Arguments), Locals: convertValues(info.Locals)}},
	}
	if info.Goroutine != nil {
		e.Goroutine = domain.GoroutineID(info.Goroutine.ID)
	}
	if p.Detail == domain.DetailFull {
		cfg := loadConfig
		if frames, err := s.srv.client.Stacktrace(int64(e.Goroutine), stackDepth, 0, 0, &cfg); err == nil && len(frames) > 0 {
			e.Values = e.Values[:0]
			for _, f := range frames[:min(len(frames), len(e.Stack))] {
				e.Values = append(e.Values, domain.FrameValues{Args: convertValues(f.Arguments), Locals: convertValues(f.Locals)})
			}
		}
	}
	if len(e.Values) > len(e.Stack) {
		e.Values = e.Values[:len(e.Stack)]
	}
	if len(p.Extract) > 0 {
		e.Extracted = make(map[string]string, len(p.Extract))
		for i, x := range p.Extract {
			var text string
			if i < len(info.Variables) {
				text = extractedText(&info.Variables[i])
			}
			e.Extracted[x.Name] = text
		}
	}
	return e
}
