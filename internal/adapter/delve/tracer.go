// Package delve は、Delve（https://github.com/go-delve/delve）で動いているプロセスを追う実装。
// port.Tracer（止めずに観測する tracepoint）と port.Debugger（止めて調べるブレークポイント）を実装する。Delve の Go のパッケージに依存するのはこのパッケージだけにする
// （docs/decisions/0001 の「決めたこと」の8）。
//
// Delve とは JSON-RPC（service/rpc2）で話す（docs/decisions/0005 の「決めたこと」の3）。クライアントは go.mod の
// 1つのバージョンで、対象の Go のバージョンから選んだバージョンの dlv と話す。バージョンごとの互換性は、build tag で分けた契約テストで確かめる
// （contract_delve_test.go）。
package delve

import (
	"context"
	"errors"
	"fmt"
	"net/rpc"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-delve/delve/service/api"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/lossy"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/sourcepath"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

const (
	// defaultEventBuffer は1つのアタッチで溜めるイベントの数のデフォルト（Config.EventBuffer）。
	// 溢れたイベントは捨て、その数を Lost で知らせる。待つと、イベントを読む側が遅いだけで
	// 対象が tracepoint で止まったままになるため。
	defaultEventBuffer = 4096
	// stackDepth は、イベントに載せるスタックのフレームの数の上限。
	stackDepth = 32
	// haltRetry は、Halt が Continue の合間に届いて効かなかったときに、もう一度 Halt するまでの時間。
	haltRetry = 100 * time.Millisecond
)

// loadConfig は、tracepoint で値を読む範囲。命中ごとの負荷を抑えるため狭くする（docs/experiments/0004 の案A）。
var loadConfig = api.LoadConfig{FollowPointers: true, MaxVariableRecurse: 1, MaxStringLen: 128, MaxArrayValues: 16, MaxStructFields: -1}

// Tracer は port.Tracer の Delve の実装。
type Tracer struct {
	cfg Config
}

var _ port.Tracer = (*Tracer)(nil)

// NewTracer は Tracer を返す。
func NewTracer(cfg Config) *Tracer { return &Tracer{cfg: cfg} }

// Attach は port.Tracer を満たす。対象の Go のバージョンに合うバージョンの dlv をアタッチする。
func (t *Tracer) Attach(ctx context.Context, p domain.Process) (port.TraceSession, error) {
	srv, err := startServer(ctx, t.cfg, p)
	if err != nil {
		return nil, err
	}
	events := make(chan domain.TracerEvent, t.cfg.withDefaults().EventBuffer)
	s := &session{
		srv:     srv,
		process: p,
		events:  events,
		out:     lossy.ForTracer(events, p.Component, time.Now),
		ops:     make(chan *op, 1),
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
		probes:  map[int]placed{},
	}
	s.tree = srv.sourceTree()
	go s.run()
	return s, nil
}

// op は、止めてから行う観測する箇所の置き換え。run が apply して err を書いてから done を閉じる。
type op struct {
	probes []domain.Probe
	// rejected は、apply が外した定義。done が閉じたあとに読む。
	rejected []domain.RejectedProbe
	err      error
	done     chan struct{}
}

// session は port.TraceSession を満たす。
//
// run の goroutine だけが dlv に Continue を送り、対象が止まっているあいだに置き換え（op）を行う。
// tracepoint で止まるたびに Continue が戻るので、イベントを作ってすぐに Continue し直す。
// ほかの goroutine は、op を置いてから Halt を送り、run の Continue を戻させる。
type session struct {
	srv     *server
	process domain.Process
	tree    sourcepath.Tree
	events  chan domain.TracerEvent
	// out は、溢れた分を捨てて数え、Lost で知らせる送信側。run の goroutine だけが触る。
	out *lossy.Sender[domain.TracerEvent]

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

	// probes は Delve のブレークポイントの ID から置いた観測する箇所を引く。run の goroutine だけが触る。
	// 戻りの観測は戻りのアドレスごとにブレークポイントを置くので、複数の ID が同じ観測する箇所を指す。
	probes map[int]placed
}

// placed は、置いた観測する箇所。file は行の観測で置いたデバッグ情報のパス（resolveFile）。
type placed struct {
	probe domain.Probe
	file  string
}

// SetProbes は port.TraceSession を満たす。ほかのコンポーネントの観測する箇所は無視する。
// 定義のせいではない失敗のときは、観測する箇所を空にしてエラーを返す。ctx が先に終わったとき、run が受け取る前なら
// 置き換えを取り下げ、受け取ったあとなら置き換えはそのまま行われる。
func (s *session) SetProbes(ctx context.Context, probes []domain.Probe) ([]domain.RejectedProbe, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.detached {
		return nil, fmt.Errorf("delve: session is detached: %w", domain.ErrNotReady)
	}
	o := &op{probes: slices.Clone(probes), done: make(chan struct{})}
	s.ops <- o // mu で1つずつにしていて、残った op は下で取り下げるので、空いている
	err := s.srv.haltUntil(ctx, nil, o.done, s.done)
	select {
	case <-o.done:
		return o.rejected, o.err
	default:
	}
	select {
	case <-s.ops: // run が受け取っていなければ取り下げる
	default:
	}
	if err != nil {
		return nil, err
	}
	return nil, s.ended()
}

// ended は、run が終わったあとの操作に返すエラー。done が閉じたあとに呼ぶ。
func (s *session) ended() error {
	err := s.runErr
	if err == nil {
		err = domain.ErrNotReady
	}
	return fmt.Errorf("delve: tracing of process %d ended: %w", s.process.PID, err)
}

// Events は port.TraceSession を満たす。
func (s *session) Events() <-chan domain.TracerEvent { return s.events }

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
	ctx, cancel := detachContext(ctx)
	defer cancel()
	haltErr := s.srv.haltUntil(ctx, nil, s.done, nil)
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
	defer s.out.Flush()
	for {
		for drained := false; !drained; {
			select {
			case <-s.stop:
				return
			case o := <-s.ops:
				o.rejected, o.err = s.apply(o.probes)
				close(o.done)
			default:
				drained = true
			}
		}
		state, err := s.srv.resume()
		if err != nil {
			select {
			case <-s.stop: // Detach が接続を閉じた
			default:
				s.runErr = fmt.Errorf("delve: continue: %w", err)
			}
			return
		}
		if state.Exited {
			s.targetExited = true
			s.runErr = fmt.Errorf("delve: process %d exited with status %d", s.process.PID, state.ExitStatus)
			return
		}
		now := time.Now()
		for _, th := range state.Threads {
			if th.Breakpoint == nil || th.BreakpointInfo == nil {
				continue
			}
			if pl, ok := s.probes[th.Breakpoint.ID]; ok {
				s.out.Send(domain.TracedEvent(s.event(th, pl, now)))
			}
		}
	}
}

// apply は、tracepoint をすべて外してから probes の tracepoint を置く。定義のせいで置けない（domain.ErrInvalidArgument）ものは
// 外して返す。
func (s *session) apply(probes []domain.Probe) ([]domain.RejectedProbe, error) {
	if err := s.clear(func(placed) bool { return true }); err != nil {
		return nil, err
	}
	var rejected []domain.RejectedProbe
	for _, p := range probes {
		if p.Component != s.process.Component {
			continue
		}
		err := s.place(p)
		if errors.Is(err, domain.ErrInvalidArgument) {
			rejected = append(rejected, domain.NewRejectedProbe(p.ID, err))
			// 戻りの一部だけなど、途中まで置いた分を残さない。
			err = s.clear(func(pl placed) bool { return pl.probe.ID == p.ID })
		}
		if err != nil {
			_ = s.clear(func(placed) bool { return true })
			return nil, err
		}
	}
	return rejected, nil
}

// clear は、置いた tracepoint のうち match が真を返すものを外す。失敗しても最後まで外し、最初のエラーを返す。
func (s *session) clear(match func(placed) bool) error {
	var firstErr error
	for id, pl := range s.probes {
		if !match(pl) {
			continue
		}
		if _, err := s.srv.client.ClearBreakpoint(id); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("delve: clear tracepoint %d: %w", id, err)
		}
		delete(s.probes, id)
	}
	return firstErr
}

// place は p の tracepoint を置く。入口は関数の名前で、行はファイルと行で置く。戻りは関数の戻りのアドレスごとに
// TraceReturn のブレークポイントを置く（dlv の trace コマンドと同じ置き方）。観測できない位置は
// domain.ErrInvalidArgument を包んだエラーにする（port.TraceSession.SetProbes）。
func (s *session) place(p domain.Probe) error {
	if err := p.ValidatePoint(); err != nil {
		return fmt.Errorf("delve: %w", err)
	}
	// 式は Delve にそのまま渡すので、文法の外の式（関数の呼び出しなど）を Delve に評価させない。
	if err := p.ValidateExprs(); err != nil {
		return domain.WithRejectCause(fmt.Errorf("delve: %w", err), domain.RejectBadExpression)
	}
	req := breakpointRequest(p)
	switch p.Point() {
	case domain.ProbeLine:
		return s.placeLine(p, req)
	case domain.ProbeReturn:
		return s.placeReturns(p, req)
	default:
		return s.placeFunction(p, req)
	}
}

// breakpointRequest は、観測 p のどの箇所にも共通する Delve のトレースポイントの要求を作る。置く場所は呼び出し側が
// 埋める。
func breakpointRequest(p domain.Probe) api.Breakpoint {
	exprs := make([]string, len(p.Extract))
	for i, x := range p.Extract {
		exprs[i] = x.Expr
	}
	cfg := loadConfig
	return api.Breakpoint{
		Cond:       p.Condition,
		Tracepoint: true,
		Goroutine:  true,
		Stacktrace: stackDepth,
		Variables:  exprs,
		LoadArgs:   &cfg,
		LoadLocals: &cfg,
	}
}

// placeLine は行の観測を置く。
func (s *session) placeLine(p domain.Probe, req api.Breakpoint) error {
	file, err := s.resolveFile(p)
	if err != nil {
		return err
	}
	req.File, req.Line = file, p.Line
	bp, err := s.srv.client.CreateBreakpoint(&req)
	if err != nil {
		return fmt.Errorf("delve: set probe %q on %s:%d: %w", p.ID, p.File, p.Line, locationError(err))
	}
	s.probes[bp.ID] = placed{probe: p, file: file}
	// Delve は文のない行を次の文の行に寄せることがある。違う行や違う関数に置いたら、観測する箇所を誤らないよう外す。
	if bp.File != file || bp.Line != p.Line || !sameFunction(bp.FunctionName, s.srv.functionName(p.Function)) {
		return domain.WithRejectCause(fmt.Errorf("delve: probe %q on %s:%d resolved to %s at %s:%d, not in %s: %w",
			p.ID, p.File, p.Line, bp.FunctionName, s.tree.Rel(bp.File), bp.Line, p.Function, domain.ErrInvalidArgument), domain.RejectLineMissing)
	}
	return nil
}

// placeReturns は戻りの観測を、関数のすべての戻るアドレスに置く。
func (s *session) placeReturns(p domain.Probe, req api.Breakpoint) error {
	addrs, err := s.srv.client.FunctionReturnLocations(s.srv.functionName(p.Function))
	if err != nil {
		return fmt.Errorf("delve: find the returns of %s for probe %q: %w", p.Function, p.ID, locationError(err))
	}
	if len(addrs) == 0 {
		return fmt.Errorf("delve: %s has no return for probe %q: %w", p.Function, p.ID, domain.ErrInvalidArgument)
	}
	req.Tracepoint, req.TraceReturn = false, true
	for _, addr := range addrs {
		r := req
		r.Addr = addr
		bp, err := s.srv.client.CreateBreakpoint(&r)
		if err != nil {
			return fmt.Errorf("delve: set probe %q on a return of %s: %w", p.ID, p.Function, locationError(err))
		}
		s.probes[bp.ID] = placed{probe: p}
	}
	return nil
}

// placeFunction は関数の入口の観測を置く。
func (s *session) placeFunction(p domain.Probe, req api.Breakpoint) error {
	req.FunctionName = s.srv.functionName(p.Function)
	bp, err := s.srv.client.CreateBreakpoint(&req)
	if err != nil {
		return fmt.Errorf("delve: set probe %q on %s: %w", p.ID, p.Function, locationError(err))
	}
	s.probes[bp.ID] = placed{probe: p}
	return nil
}

// resolveFile は、行の観測の File（リポジトリからの相対パス）を、対象のデバッグ情報にあるソースのパスに直す。
// Delve には、対象のデバッグ情報にあるパスだけを渡し、定義の文字列をそのまま渡さない。ルートの下の絶対パスが
// あればそれを、なければ末尾が File と一致するパスが1つだけのときにそれを使う。-trimpath なしでビルドした etcd の
// ように、ほかのモジュールのファイルがルートの外の絶対パスになっていても、末尾で決まる。
func (s *session) resolveFile(p domain.Probe) (string, error) {
	file, err := domain.CleanRepoPath(p.File)
	if err != nil || file != p.File {
		return "", fmt.Errorf("delve: probe %q: file %q must be a clean path relative to the repository: %w", p.ID, p.File, domain.ErrInvalidArgument)
	}
	built := s.tree.Built(file)
	sources, err := s.srv.client.ListSources(regexp.QuoteMeta(built) + "$")
	if err != nil {
		return "", fmt.Errorf("delve: list the sources for probe %q: %w", p.ID, err)
	}
	want := s.tree.Abs(file)
	var matches []string
	for _, src := range sources {
		if src == want {
			return src, nil
		}
		if src == built || strings.HasSuffix(src, "/"+built) {
			matches = append(matches, src)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		err := fmt.Errorf("delve: probe %q: %s is not in the debug information of process %d: %w", p.ID, file, s.process.PID, domain.ErrInvalidArgument)
		return "", domain.WithRejectCause(err, domain.RejectFileMissing)
	default:
		return "", fmt.Errorf("delve: probe %q: %s matches %d sources %v: %w", p.ID, file, len(matches), matches, domain.ErrInvalidArgument)
	}
}

// sameFunction は、Delve が置いた位置の関数 got（型引数を除いた名前。空なら Delve が返さなかった）が、
// 定義の関数 want と同じかを返す。
func sameFunction(got, want string) bool {
	if got == "" || got == want {
		return true
	}
	// 総称関数の定義は pkg.(*T[...]).F のように型引数を書くことがある。Delve は型引数を除いた名前を返す。
	var b strings.Builder
	depth := 0
	for _, r := range want {
		switch {
		case r == '[':
			depth++
		case r == ']' && depth > 0:
			depth--
		case depth == 0:
			b.WriteRune(r)
		}
	}
	return depth == 0 && got == b.String()
}

// locationError は、ブレークポイントを置けなかったエラーを分ける。dlv が返したエラー（関数や行が見つからない、
// 条件の式が書けないなど）は定義のエラーとして domain.ErrInvalidArgument も包む。接続のエラーはそのまま返す。
func locationError(err error) error {
	var se rpc.ServerError
	if errors.As(err, &se) {
		return fmt.Errorf("%w (%w)", err, domain.ErrInvalidArgument)
	}
	return err
}

// event は、tracepoint で止まったスレッドからイベントを作る。DetailFull のときは、Continue し直す前に、
// スタックのすべてのフレームの引数とローカル変数を読む。
func (s *session) event(th *api.Thread, pl placed, now time.Time) domain.Event {
	p := pl.probe
	info := th.BreakpointInfo
	e := domain.Event{
		Probe:     p.ID,
		Component: s.process.Component,
		Function:  p.Function,
		Goroutine: domain.GoroutineID(th.GoroutineID),
		Time:      now,
		Stack:     convertFrames(s.tree, info.Stacktrace),
		Values:    []domain.FrameValues{{Args: convertValues(info.Arguments, nil), Locals: convertValues(info.Locals, nil)}},
	}
	if info.Goroutine != nil {
		e.Goroutine = domain.GoroutineID(info.Goroutine.ID)
	}
	// 行の観測では、置いたファイルの先頭のフレームを定義の File で表す。ルートの外のパスに置いたときも、
	// 行のイベントの Stack[0].File は Probe.File と同じにする（port.TraceSession.Events）。
	if pl.file != "" && len(info.Stacktrace) > 0 && info.Stacktrace[0].File == pl.file && len(e.Stack) > 0 {
		e.Stack[0].File = p.File
	}
	if p.Detail == domain.DetailFull {
		cfg := loadConfig
		if frames, err := s.srv.client.Stacktrace(int64(e.Goroutine), stackDepth, 0, 0, &cfg); err == nil && len(frames) > 0 {
			e.Values = e.Values[:0]
			for _, f := range frames[:min(len(frames), len(e.Stack))] {
				e.Values = append(e.Values, domain.FrameValues{Args: convertValues(f.Arguments, nil), Locals: convertValues(f.Locals, nil)})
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
