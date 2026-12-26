package delve

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-delve/delve/service/api"
	"github.com/go-delve/delve/service/rpc2"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/sourcepath"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

const (
	// stopBuffer は Stopped のチャネルに溜める通知の数。止まるたびに1つ送り、続きを実行するまで次は来ないので、
	// 読み手が Stopped を読まずに Continue を繰り返したときだけ溢れる。溢れたら古い通知から捨てる
	// （古い通知は、もう続きを実行したあとの止まり方なので、Stack に使えない）。
	stopBuffer = 16
	// allFrames は、Stack の depth が 0 以下のときに読むフレームの数の上限。Delve は上限なしで読めないので、
	// Kubernetes のスタック（数十フレーム）より十分大きくする。
	allFrames = 1024
)

// debugLoadConfig は、止まったときに値を読む範囲（ポインタをたどる回数など）。範囲の外の値には Ref を付けて、LoadValue であとから開く。
var debugLoadConfig = api.LoadConfig{FollowPointers: true, MaxVariableRecurse: 1, MaxStringLen: 256, MaxArrayValues: 64, MaxStructFields: -1}

// Debugger は port.Debugger の Delve の実装。
type Debugger struct {
	cfg Config
	// movers は、ブレークポイントのアドレスの直し方（moverOf）。
	movers moverSource
}

var _ port.Debugger = (*Debugger)(nil)

// NewDebugger は Debugger を返す。cfg.EventBuffer は使わない。
func NewDebugger(cfg Config) *Debugger { return &Debugger{cfg: cfg, movers: moverOf} }

// Attach は port.Debugger を満たす。対象の Go のバージョンに合うバージョンの dlv をアタッチする。
// ptrace でアタッチするので、同じプロセスに Tracer と同時にはアタッチできない。
func (d *Debugger) Attach(ctx context.Context, p domain.Process) (port.DebugSession, error) {
	srv, err := startServer(ctx, d.cfg, p)
	if err != nil {
		return nil, err
	}
	s := &debugSession{
		srv:         srv,
		process:     p,
		movers:      d.movers,
		tree:        srv.sourceTree(),
		stopped:     make(chan domain.StopEvent, stopBuffer),
		ops:         make(chan *debugOp, 1),
		resume:      make(chan struct{}),
		stop:        make(chan struct{}),
		done:        make(chan struct{}),
		breakpoints: map[int]domain.Location{},
		refs:        newValueRefs(),
	}
	go s.run()
	return s, nil
}

// debugOp は、対象が止まっているあいだに run の goroutine で行う操作。run が fn を呼んで err を書いてから done を閉じる。
type debugOp struct {
	fn   func() error
	err  error
	done chan struct{}
}

// debugSession は port.DebugSession を満たす。
//
// dlv に resume を送るのは run の goroutine だけ（run が終わったあとの server.takeTraps を除く）。ブレークポイントで止まったら paused にして StopEvent を送り、
// Continue が来るまで resume しない。ブレークポイントの置き換え（debugOp）は run の goroutine で行う。
// 動いているあいだは、置き換えを置いてから Halt を送り、run の resume を戻させる（Tracer と同じ）。
// 止まっているあいだは Halt を送らない（server.haltUntil）。ただし、ブレークポイントに当たってから run が paused にする
// までのわずかなあいだに置き換えの Halt が重なると、止まっている対象に Halt が届きうる。
// Stack と LoadValue は、止まっているあいだだけ、呼んだ goroutine から読む。
type debugSession struct {
	srv     *server
	process domain.Process
	movers  moverSource
	tree    sourcepath.Tree
	stopped chan domain.StopEvent

	// mu はすべての操作を1つずつにする。paused が true から false になるのは mu を持つ Continue だけなので、
	// mu を持っているあいだに paused が true なら、run は Continue を待っていて、dlv に何も送らない。
	mu       sync.Mutex
	detached bool
	paused   atomic.Bool
	ops      chan *debugOp
	// resume は Continue が run に続きの実行を伝える。
	resume chan struct{}
	// stop は Detach が閉じ、run に終わるよう伝える。
	stop chan struct{}
	// done は run が終わると閉じる。runErr と targetExited は done が閉じたあとに読む。
	done         chan struct{}
	runErr       error
	targetExited bool

	// bpMu は breakpoints を守る。breakpoints は Delve のブレークポイントの ID から位置を引く。
	bpMu        sync.Mutex
	breakpoints map[int]domain.Location

	// refs は、LoadValue で開く値。止まっているあいだだけ使え、Continue で捨てる。mu を持って触る。
	refs valueRefs
}

// SetBreakpoint は port.DebugSession を満たす。Location は Function を優先し、なければ File と Line を使う。
// File はリポジトリからの相対パス（domain.Frame.File と同じ）でも、デバッグ情報の絶対パスでもよい。
// eBPF の入口の uprobe と重なるアドレスと、中断のあとにやり直す命令の列の先頭には置かず、置き直す（probeentry.go）。
// ctx が先に終わったとき、run が受け取る前なら取り下げ、受け取ったあとならブレークポイントはそのまま置かれる。
func (s *debugSession) SetBreakpoint(ctx context.Context, loc domain.Location) (domain.Breakpoint, error) {
	req := &api.Breakpoint{FunctionName: loc.Function}
	switch {
	case loc.Function != "":
	case loc.File != "" && loc.Line > 0:
		req.File, req.Line = s.tree.Abs(loc.File), loc.Line
	default:
		return domain.Breakpoint{}, fmt.Errorf("delve: breakpoint location %+v: %w", loc, domain.ErrInvalidArgument)
	}
	// バイナリを読むのは時間がかかりうるので、対象を止める前にする。
	mover, err := s.movers(s.process)
	if err != nil {
		return domain.Breakpoint{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var id int
	err = s.call(ctx, func() error {
		// call が先に戻っても、この関数は動いていることがあるので、ここで閉じる。呼ばれなければ、ファイルは GC が閉じる。
		defer mover.close()
		if loc.Function != "" {
			req.FunctionName = s.srv.functionName(loc.Function)
		}
		bp, err := s.create(req, mover)
		if err != nil {
			return fmt.Errorf("delve: set breakpoint at %+v: %w", loc, placeError(err))
		}
		s.bpMu.Lock()
		s.breakpoints[bp.ID] = loc
		s.bpMu.Unlock()
		id = bp.ID
		return nil
	})
	if err != nil {
		return domain.Breakpoint{}, err
	}
	return domain.Breakpoint{ID: domain.BreakpointID(strconv.Itoa(id)), Location: loc}, nil
}

// placeErrors は、場所がバイナリにないときの Delve のエラーの文と、それが表す domain のエラー。Delve は RPC のエラーを文でだけ返すので、
// 文で見分ける（pkg/proc の ErrFunctionNotFound と ErrCouldNotFindLine）。先頭が大文字の Delve もあるので、小文字にして比べる。
var placeErrors = []struct {
	text string
	err  error
}{
	{"could not find function", domain.ErrFunctionNotInBinary},
	{"could not find file", domain.ErrFileNotInBinary},
	{"could not find statement", domain.ErrLineNotInBinary},
}

// placeError は、ブレークポイントを置けなかった Delve のエラー err に、場所がバイナリにないという理由が読めれば、その domain の
// エラーを添える。err の文は変えない。
func placeError(err error) error {
	text := strings.ToLower(err.Error())
	for _, p := range placeErrors {
		if strings.Contains(text, p.text) {
			return &unplacedError{reason: p.err, err: err}
		}
	}
	return err
}

// unplacedError は、文は元のエラー err のままで、errors.Is では reason とも一致するエラー。
type unplacedError struct{ reason, err error }

func (e *unplacedError) Error() string   { return strings.TrimSpace(e.err.Error()) }
func (e *unplacedError) Unwrap() []error { return []error{e.reason, e.err} }

// create は req のブレークポイントを置き、置いたアドレスを mover が変えたら、外して変えたアドレスに置き直す。run の goroutine で
// 呼ぶ（対象が止まっているあいだ）。
func (s *debugSession) create(req *api.Breakpoint, mover addrMover) (*api.Breakpoint, error) {
	bp, err := s.srv.client.CreateBreakpoint(req)
	if err != nil {
		return nil, err
	}
	addrs, moveErr := mover.move(bp.Addrs, req.FunctionName != "")
	if moveErr == nil && slices.Equal(addrs, bp.Addrs) {
		return bp, nil
	}
	if _, err := s.srv.client.ClearBreakpoint(bp.ID); err != nil {
		return nil, errors.Join(moveErr, fmt.Errorf("clear %d to move it: %w", bp.ID, err))
	}
	if moveErr != nil {
		return nil, moveErr
	}
	return s.srv.client.CreateBreakpoint(&api.Breakpoint{Addrs: addrs})
}

// ClearBreakpoint は port.DebugSession を満たす。
func (s *debugSession) ClearBreakpoint(ctx context.Context, id domain.BreakpointID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, err := strconv.Atoi(string(id))
	s.bpMu.Lock()
	_, ok := s.breakpoints[n]
	s.bpMu.Unlock()
	if err != nil || !ok {
		return fmt.Errorf("delve: breakpoint %q: %w", id, domain.ErrNotFound)
	}
	return s.call(ctx, func() error {
		if _, err := s.srv.client.ClearBreakpoint(n); err != nil {
			return fmt.Errorf("delve: clear breakpoint %d: %w", n, err)
		}
		s.bpMu.Lock()
		delete(s.breakpoints, n)
		s.bpMu.Unlock()
		return nil
	})
}

// call は fn を run の goroutine で呼ばせて、その結果を返す。動いているあいだは Halt で止めさせる。mu を持って呼ぶ。
func (s *debugSession) call(ctx context.Context, fn func() error) error { return s.await(ctx, nil, fn) }

// await は call と同じに fn を呼ばせ、fn が終わるか、fn が started を閉じるまで待つ。started を閉じた fn は、戻るまで run の
// goroutine を使い続ける（対象は止まったまま）。started が nil なら、fn が終わるまで待つ。mu を持って呼ぶ。
func (s *debugSession) await(ctx context.Context, started <-chan struct{}, fn func() error) error {
	if s.detached {
		return fmt.Errorf("delve: session is detached: %w", domain.ErrNotReady)
	}
	o := &debugOp{fn: fn, done: make(chan struct{})}
	s.ops <- o // mu で1つずつにしていて、残った op は下で取り下げるので、空いている
	ready := started
	if ready == nil {
		ready = o.done
	}
	err := s.srv.haltUntil(ctx, s.paused.Load, ready, s.done)
	select {
	case <-started:
		return nil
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
func (s *debugSession) ended() error {
	err := s.runErr
	if err == nil {
		err = domain.ErrNotReady
	}
	return fmt.Errorf("delve: debugging of process %d ended: %w", s.process.PID, err)
}

// ready は、止まっていて読めるときに nil を返す。mu を持って呼ぶ。
func (s *debugSession) ready() error {
	if s.detached {
		return fmt.Errorf("delve: session is detached: %w", domain.ErrNotReady)
	}
	select {
	case <-s.done:
		return s.ended()
	default:
	}
	if !s.paused.Load() {
		return fmt.Errorf("delve: process %d is not stopped: %w", s.process.PID, domain.ErrNotReady)
	}
	return nil
}

// Stopped は port.DebugSession を満たす。
func (s *debugSession) Stopped() <-chan domain.StopEvent { return s.stopped }

// Stack は port.DebugSession を満たす。止まっていない goroutine も、止まっているあいだなら読める。
func (s *debugSession) Stack(_ context.Context, g domain.GoroutineID, depth int) ([]domain.Frame, []domain.FrameValues, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ready(); err != nil {
		return nil, nil, err
	}
	return readStack(s.srv.client, s.tree, g, depth, s.refs.of(int64(g)))
}

// readStack は、goroutine g のスタックと値を読む（DebugSession.Stack と、ダンプの SnapshotView.Stack で共通）。
// 知らない goroutine には domain.ErrNotFound を返す。
func readStack(c *rpc2.RPCClient, tree sourcepath.Tree, g domain.GoroutineID, depth int, ref refFunc) ([]domain.Frame, []domain.FrameValues, error) {
	// Go の goroutine の ID は 1 から。Delve は -1 を「いまの goroutine」と読むので、渡す前に断る。
	if g <= 0 {
		return nil, nil, fmt.Errorf("delve: goroutine %d: %w", g, domain.ErrNotFound)
	}
	n := depth
	if n <= 0 {
		n = allFrames
	}
	cfg := debugLoadConfig
	frames, err := c.Stacktrace(int64(g), n, 0, 0, &cfg)
	if err != nil {
		if strings.Contains(err.Error(), "unknown goroutine") {
			return nil, nil, fmt.Errorf("delve: goroutine %d: %w", g, domain.ErrNotFound)
		}
		return nil, nil, fmt.Errorf("delve: stack of goroutine %d: %w", g, err)
	}
	frames = frames[:min(len(frames), n)] // Delve は depth より1つ多く返す
	values := make([]domain.FrameValues, 0, len(frames))
	for _, f := range frames {
		values = append(values, domain.FrameValues{Args: convertValues(f.Arguments, ref), Locals: convertValues(f.Locals, ref)})
	}
	return convertFrames(tree, frames), values, nil
}

// LoadValue は port.DebugSession を満たす。参照は、それを返した Stack と同じ止まり方のあいだだけ使える。
// 続きを実行したあとの参照には domain.ErrNotFound を返す。
func (s *debugSession) LoadValue(_ context.Context, ref domain.ValueRef) (domain.Value, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.refs.get(ref)
	if !ok {
		return domain.Value{}, fmt.Errorf("delve: value %q: %w", ref, domain.ErrNotFound)
	}
	if err := s.ready(); err != nil {
		return domain.Value{}, err
	}
	return loadValue(s.srv.client, ref, r, s.refs.of(r.goroutine))
}

// loadValue は、参照 id が指す値 r の中身を読む（DebugSession.LoadValue と、ダンプの SnapshotView.LoadValue で共通）。
func loadValue(c *rpc2.RPCClient, id domain.ValueRef, r valueRef, ref refFunc) (domain.Value, error) {
	v, err := c.EvalVariable(api.EvalScope{GoroutineID: r.goroutine}, r.expr, debugLoadConfig)
	if err != nil {
		return domain.Value{}, fmt.Errorf("delve: load value %q (%s): %w", id, r.expr, err)
	}
	out := convertValue(v, ref)
	out.Name = r.name
	return out, nil
}

// Continue は port.DebugSession を満たす。それまでに LoadValue のために返した参照は使えなくなる。
func (s *debugSession) Continue(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ready(); err != nil {
		return err
	}
	// run が次に止まって paused を true にするより前に、false にしておく。
	s.paused.Store(false)
	s.refs.clear()
	select {
	case s.resume <- struct{}{}:
		return nil
	case <-s.done:
		return s.ended()
	}
}

// Detach は port.DebugSession を満たす。ブレークポイントをすべて外して取り外し、対象を動かし続ける
// （止まっていれば、そこから続きを実行する）。ソケットのディレクトリも消す。2回目以降は何もせずに nil を返す。
// ほかの操作が dlv の応答を待っていて ctx が終わったら、接続を閉じて、その操作をやめさせる。
func (s *debugSession) Detach(ctx context.Context) error {
	ctx, cancel := detachContext(ctx)
	defer cancel()
	giveUp := context.AfterFunc(ctx, func() { _ = s.srv.conn.Close() })
	defer giveUp()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.detached {
		return nil
	}
	s.detached = true
	s.refs.clear()
	close(s.stop)
	// 止まっていれば run は Continue を待っているので、Halt を送らずに終わる。
	haltErr := s.srv.haltUntil(ctx, s.paused.Load, s.done, nil)
	err := s.srv.close(ctx)
	<-s.done // 接続を閉じたので、run の resume も戻る
	if s.targetExited {
		// 対象が先に終わっていれば、取り外しの失敗は問わない。
		return nil
	}
	if err == nil {
		err = haltErr
	}
	return err
}

// run は、Detach か対象の終わりまで、対象を動かし、ブレークポイントで止まったら Continue を待つ。
func (s *debugSession) run() {
	defer close(s.done)
	defer close(s.stopped)
	// waiting は、止まっていて Continue を待っているか。paused は、StopEvent を受け取った側の Continue が、ここへ戻る前に false に
	// することがあるので、待つかどうかには使わない（使うと、Continue を待たずに動かし、Continue が送る先を失って戻らなくなる）。
	waiting := false
	for {
		if waiting {
			select {
			case <-s.stop:
				return
			case o := <-s.ops:
				s.do(o)
				continue
			case <-s.resume:
				waiting = false
			}
		}
		for drained := false; !drained; {
			select {
			case <-s.stop:
				return
			case o := <-s.ops:
				s.do(o)
			default:
				drained = true
			}
		}
		state, err := s.srv.resume()
		select {
		case <-s.stop: // Detach が Halt を送ったか、接続を閉じた
			return
		default:
		}
		if err != nil {
			s.runErr = fmt.Errorf("delve: continue: %w", err)
			return
		}
		if state.Exited {
			s.targetExited = true
			s.runErr = fmt.Errorf("delve: process %d exited with status %d", s.process.PID, state.ExitStatus)
			return
		}
		if e, ok := s.stopEvent(state); ok {
			waiting = true
			s.paused.Store(true) // 通知を読んだ側が Stack を呼べるよう、送る前にする
			s.send(e)
		}
	}
}

func (s *debugSession) do(o *debugOp) {
	o.err = o.fn()
	close(o.done)
}

// stopEvent は、このセッションで置いたブレークポイントで止まったスレッドから通知を作る。Delve は1つのブレークポイントで
// プロセス全体を止める（docs/experiments/0005）ので、同時に複数のスレッドが当たっても通知は1つにし、
// Delve が選んだ現在のスレッドを優先する。Delve が自分で置くブレークポイント（unrecovered-panic など）は無視する。
func (s *debugSession) stopEvent(state *api.DebuggerState) (domain.StopEvent, bool) {
	threads := state.Threads
	if state.CurrentThread != nil {
		threads = append([]*api.Thread{state.CurrentThread}, threads...)
	}
	s.bpMu.Lock()
	defer s.bpMu.Unlock()
	for _, th := range threads {
		if th == nil || th.Breakpoint == nil {
			continue
		}
		if _, ok := s.breakpoints[th.Breakpoint.ID]; ok {
			return domain.StopEvent{
				Breakpoint: domain.BreakpointID(strconv.Itoa(th.Breakpoint.ID)),
				Goroutine:  domain.GoroutineID(th.GoroutineID),
				Time:       time.Now(),
			}, true
		}
	}
	return domain.StopEvent{}, false
}

// send は e を送る。満杯なら古い通知を捨てて送る（stopBuffer）。
func (s *debugSession) send(e domain.StopEvent) {
	for {
		select {
		case s.stopped <- e:
			return
		default:
			select {
			case <-s.stopped:
			default:
			}
		}
	}
}
