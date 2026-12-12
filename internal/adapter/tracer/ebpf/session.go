//go:build linux

package ebpf

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/sourcepath"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/expr"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/uprobe"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// pollInterval は、ring buffer を見に行く間隔。カーネルのプログラムは読み手を起こさないので（実験 0012 の提案の1）、
// イベントはこの間隔だけ遅れて届く。
const pollInterval = 10 * time.Millisecond

// session は port.TraceSession を満たす。
//
// run の goroutine だけが ring buffer を読み、イベントを送る。SetProbes は番地ごとの読む手順を置き換えて uprobe を
// 付け直すだけで、対象を止めない。記録は観測の番号（site の番号）で、置いた観測を引く。
type session struct {
	process domain.Process
	path    string
	bin     *binfo.Binary
	objs    *uprobe.Objects
	how     uprobe.Method
	root    string
	bias    uint64
	clock   int64 // CLOCK_MONOTONIC のナノ秒に足すと壁時計になる差
	events  chan domain.Event

	// mu は SetProbes と Detach を1つずつにする。slots、links、next は mu を持って触る。
	mu       sync.Mutex
	detached bool
	slots    map[uint64][]uint32 // 実行時の番地から、置いた観測の番号（idx の順）
	links    map[uint64]io.Closer
	next     uint32

	// sites は観測の番号から置いた観測を引く。今の置き方と、1つ前の置き方の番号を持つ（置き換えの直前に
	// ring buffer に入った記録も、イベントにする）。run が読み、SetProbes が書く。
	sitesMu sync.RWMutex
	sites   map[uint32]site
	prev    map[uint32]site

	// lost は、捨ててまだ Lost のイベントで知らせていない数。kernLost は、カーネルが ring buffer に書けずに
	// 数えた数のうち、lost に足したもの。どちらも run の goroutine だけが触る。
	lost     int
	kernLost uint64

	stop chan struct{} // Detach が閉じる
	done chan struct{} // run が終わると閉じる
}

// site は、1つの観測を1つの番地に置いたもの。戻りは RET の番地ごとに site になる。
type site struct {
	probe domain.Probe
	prog  *expr.Program
	// pushAt は、付けた番地の命令が push %rbp（amd64）なら true。そこでは、Linux の perf の修正（cfa7f3d2c526、
	// 古い版にも取り込まれている）があれば、カーネルがスタックに戻り番地を足すので、二重に足さない。
	pushAt bool
	// inlined は、関数が呼び出し側に埋め込まれた箇所に付けたときの、その箇所（スタックに呼び出し側の段を足す）。
	inlined *binfo.InlinedSite
}

// planned は、置く前の site。addr はバイナリの番地。
type planned struct {
	addr  uint64
	flags uint32
	site  site
}

// SetProbes は port.TraceSession を満たす。ほかのコンポーネントの観測する箇所は無視する。定義が誤っているときは、
// 前の観測する箇所を残したまま domain.ErrInvalidArgument を包んだ誤りを返す。付け直しに失敗したときは、観測する
// 箇所を空にして誤りを返す。
func (s *session) SetProbes(ctx context.Context, probes []domain.Probe) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.detached {
		return fmt.Errorf("ebpf: session is detached: %w", domain.ErrNotReady)
	}
	var plan []planned
	perAddr := map[uint64]int{}
	for _, p := range probes {
		if p.Component != s.process.Component {
			continue
		}
		ps, err := s.plan(p)
		if err != nil {
			return err
		}
		for _, x := range ps {
			if perAddr[x.addr]++; perAddr[x.addr] > uprobe.MaxPerAddress {
				return fmt.Errorf("ebpf: probe %q: more than %d probes at %#x: %w", p.ID, uprobe.MaxPerAddress, x.addr, domain.ErrInvalidArgument)
			}
		}
		plan = append(plan, ps...)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.apply(plan); err != nil {
		_ = s.apply(nil)
		return err
	}
	return nil
}

// plan は、観測する箇所 p を置く番地と、番地ごとの読む手順を決める。
func (s *session) plan(p domain.Probe) ([]planned, error) {
	if err := p.ValidatePoint(); err != nil {
		return nil, fmt.Errorf("ebpf: probe %q: %w", p.ID, err)
	}
	if err := p.ValidateExprs(); err != nil {
		return nil, fmt.Errorf("ebpf: probe %q: %w", p.ID, err)
	}
	fs, err := s.bin.Funcs(p.Function)
	var inlined []binfo.InlinedSite
	if p.Point() == domain.ProbeEntry {
		// 埋め込まれた関数は本体の入口を通らないので、呼び出し側に埋め込まれた箇所にも付ける（0007）。
		inlined = s.bin.InlinedSites(p.Function)
	}
	if err != nil && (!errors.Is(err, binfo.ErrNotFound) || len(inlined) == 0) {
		return nil, s.lookupError(p, err)
	}
	exprs := make([]string, len(p.Extract))
	for i, x := range p.Extract {
		exprs[i] = x.Expr
	}
	var out []planned
	compile := func(vars []binfo.Var, addr uint64, flags uint32, hideReturns bool, in *binfo.InlinedSite) error {
		if hideReturns {
			// 入口では名前のある戻り値に値がまだ入っていないので見せない（Delve と同じ。port.TraceSession.SetProbes）。
			kept := vars[:0]
			for _, v := range vars {
				if !v.Return {
					kept = append(kept, v)
				}
			}
			vars = kept
		}
		prog, err := expr.CompileWithValues(s.bin, vars, p.Condition, exprs)
		if err != nil {
			return fmt.Errorf("ebpf: probe %q: %w", p.ID, err)
		}
		out = append(out, planned{addr: addr, flags: flags, site: site{probe: p, prog: prog, inlined: in}})
		return nil
	}
	add := func(f *binfo.Func, addr uint64, line int, flags uint32, hideReturns bool) error {
		vars, err := s.bin.Vars(f, addr, line)
		if err != nil {
			return fmt.Errorf("ebpf: probe %q: variables of %s at %#x: %w", p.ID, f.Name, addr, err)
		}
		return compile(vars, addr, flags, hideReturns, nil)
	}
	switch p.Point() {
	case domain.ProbeLine:
		file, err := s.resolveFile(p)
		if err != nil {
			return nil, err
		}
		// 型引数のある関数は、本体のコードが形（shape）ごとの関数にあり、型ごとの関数はそれを呼ぶだけ。
		if shape, ok := shapeName(p.Function); ok {
			if sf, err := s.bin.Funcs(shape); err == nil {
				fs = append(fs, sf...)
			}
		}
		for _, f := range fs {
			addr, err := s.bin.LineAddr(f, file, p.Line)
			if errors.Is(err, binfo.ErrNotFound) {
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("ebpf: probe %q: %w", p.ID, err)
			}
			if err := add(f, addr, p.Line, 0, false); err != nil {
				return nil, err
			}
		}
		if len(out) == 0 {
			return nil, fmt.Errorf("ebpf: probe %q: %s:%d has no code in %s: %w", p.ID, p.File, p.Line, p.Function, domain.ErrInvalidArgument)
		}
	case domain.ProbeReturn:
		for _, f := range fs {
			rets, err := s.bin.Rets(f)
			if err != nil {
				return nil, fmt.Errorf("ebpf: probe %q: returns of %s: %w", p.ID, f.Name, err)
			}
			for _, r := range rets {
				if err := add(f, r, 0, uprobe.FlagReturnAddress, false); err != nil {
					return nil, err
				}
			}
		}
		if len(out) == 0 {
			return nil, fmt.Errorf("ebpf: probe %q: %s has no return: %w", p.ID, p.Function, domain.ErrInvalidArgument)
		}
	default:
		for _, f := range fs {
			// スタックを伸ばした呼び出しで2回発火しないよう、スタックの確かめの次に付ける。
			addr, err := s.bin.EntryAfterStackCheck(f)
			if err != nil {
				return nil, fmt.Errorf("ebpf: probe %q: entry of %s: %w", p.ID, f.Name, err)
			}
			if err := add(f, addr, 0, uprobe.FlagReturnAddress, true); err != nil {
				return nil, err
			}
			out[len(out)-1].site.pushAt = s.bin.PushesFramePointer(f, addr)
		}
		for i := range inlined {
			in := &inlined[i]
			vars, err := s.bin.InlinedVars(*in)
			if err != nil {
				return nil, fmt.Errorf("ebpf: probe %q: variables of %s inlined at %#x: %w", p.ID, p.Function, in.PC, err)
			}
			// 呼び出しの命令はないので、戻り番地は読まない（スタックの2段目は呼び出し側の段を足す）。
			if err := compile(vars, in.PC, 0, true, in); err != nil {
				return nil, fmt.Errorf("%w (inlined in %s at %#x)", err, in.Caller.Name, in.PC)
			}
		}
	}
	return out, nil
}

// lookupError は、関数が見つからない誤りを定義の誤りとして domain.ErrInvalidArgument も包む。
func (s *session) lookupError(p domain.Probe, err error) error {
	if errors.Is(err, binfo.ErrNotFound) {
		return fmt.Errorf("ebpf: probe %q: %w (%w)", p.ID, err, domain.ErrInvalidArgument)
	}
	return fmt.Errorf("ebpf: probe %q: %w", p.ID, err)
}

// resolveFile は、行の観測の File（リポジトリからの相対パス）を、デバッグ情報にあるソースの絶対パスに直す。
// ルートの下の絶対パスがあればそれを、なければ末尾が File と一致するパスが1つだけのときにそれを使う（Delve の
// 実装と同じ決め方）。
func (s *session) resolveFile(p domain.Probe) (string, error) {
	file, err := domain.CleanRepoPath(p.File)
	if err != nil || file != p.File {
		return "", fmt.Errorf("ebpf: probe %q: file %q must be a clean path relative to the repository: %w", p.ID, p.File, domain.ErrInvalidArgument)
	}
	want := sourcepath.Abs(s.root, file)
	matches := s.bin.SourceFiles(file)
	for _, m := range matches {
		if m == want {
			return m, nil
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return "", fmt.Errorf("ebpf: probe %q: %s is not in the debug information of process %d: %w", p.ID, file, s.process.PID, domain.ErrInvalidArgument)
	default:
		return "", fmt.Errorf("ebpf: probe %q: %s matches %d sources %v: %w", p.ID, file, len(matches), matches, domain.ErrInvalidArgument)
	}
}

// apply は、置いた観測をすべて外してから plan を置く。番地ごとに読む手順を先に置き、それから uprobe を付ける
// （付けた直後の発火でも手順が見つかるように）。
func (s *session) apply(plan []planned) error {
	var firstErr error
	keep := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	for ip, l := range s.links {
		keep(l.Close())
		delete(s.links, ip)
	}
	for ip, nums := range s.slots {
		for idx := range nums {
			keep(s.objs.Delete(ip, idx))
		}
		delete(s.slots, ip)
	}
	sites := make(map[uint32]site, len(plan))
	s.sitesMu.Lock()
	s.prev, s.sites = s.sites, sites
	s.sitesMu.Unlock()
	if firstErr != nil {
		return fmt.Errorf("ebpf: remove probes: %w", firstErr)
	}

	for _, x := range plan {
		ip := x.addr + s.bias
		s.next++
		num := s.next
		s.sitesMu.Lock()
		sites[num] = x.site
		s.sitesMu.Unlock()
		if err := s.objs.Set(ip, len(s.slots[ip]), num, x.flags, x.site.prog); err != nil {
			return fmt.Errorf("ebpf: probe %q at %#x: %w", x.site.probe.ID, x.addr, err)
		}
		s.slots[ip] = append(s.slots[ip], num)
	}
	for _, x := range plan {
		ip := x.addr + s.bias
		if _, ok := s.links[ip]; ok {
			continue
		}
		off, err := s.bin.FileOffset(x.addr)
		if err != nil {
			return fmt.Errorf("ebpf: probe %q at %#x: %w", x.site.probe.ID, x.addr, err)
		}
		l, err := s.objs.Attach(s.path, off, s.process.PID, s.how)
		if err != nil {
			return fmt.Errorf("ebpf: attach probe %q at %#x of process %d: %w", x.site.probe.ID, x.addr, s.process.PID, err)
		}
		s.links[ip] = l
	}
	return nil
}

// Events は port.TraceSession を満たす。
func (s *session) Events() <-chan domain.Event { return s.events }

// Detach は port.TraceSession を満たす。uprobe をすべて外し、ring buffer に残った記録をイベントにしてから
// チャネルを閉じる。2回目以降は何もせずに nil を返す。
func (s *session) Detach(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.detached {
		return nil
	}
	s.detached = true
	var firstErr error
	for ip, l := range s.links {
		if err := l.Close(); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("ebpf: detach: %w", err)
		}
		delete(s.links, ip)
	}
	close(s.stop)
	select {
	case <-s.done:
	case <-ctx.Done():
		// run は ring buffer の残りを読み終えると終わる。待たずに閉じると、run の Read が誤りで戻る。
		if firstErr == nil {
			firstErr = ctx.Err()
		}
	}
	if err := s.objs.Close(); err != nil && firstErr == nil {
		firstErr = fmt.Errorf("ebpf: close: %w", err)
	}
	<-s.done
	s.bin.Close()
	return firstErr
}

// run は、Detach まで ring buffer の記録をイベントにして送る。Detach のあとは、残った記録を読み切ってから終わる。
func (s *session) run() {
	defer close(s.done)
	defer close(s.events)
	defer s.flushLost(true)
	for {
		stopping := false
		select {
		case <-s.stop:
			stopping = true
			s.objs.SetDeadline(time.Now())
		default:
			s.objs.SetDeadline(time.Now().Add(pollInterval))
		}
		rec, err := s.objs.Read()
		if errors.Is(err, os.ErrDeadlineExceeded) {
			s.pollLost()
			if stopping {
				return
			}
			continue
		}
		if err != nil {
			s.pollLost()
			if stopping || errors.Is(err, os.ErrClosed) {
				return
			}
			// 形の合わない記録は1件の観測として数え、捨てる。
			s.lost++
			continue
		}
		s.pollLost()
		if e, ok := s.event(rec); ok {
			s.emit(e)
		}
	}
}

// pollLost は、カーネルが ring buffer に書けずに数えた数の増えた分を lost に足す。
func (s *session) pollLost() {
	n, err := s.objs.Lost()
	if err != nil || n <= s.kernLost {
		return
	}
	s.lost += int(n - s.kernLost)
	s.kernLost = n
}

// event は記録をイベントにする。置いた観測が分からないか、条件を満たさないときは ok が false。
func (s *session) event(rec uprobe.Record) (domain.Event, bool) {
	s.sitesMu.RLock()
	st, ok := s.sites[rec.Probe]
	if !ok {
		st, ok = s.prev[rec.Probe]
	}
	s.sitesMu.RUnlock()
	if !ok {
		return domain.Event{}, false
	}
	match, extracted := st.prog.Eval(rec.Frame, s.bias)
	if !match {
		return domain.Event{}, false
	}
	p := st.probe
	e := domain.Event{
		Probe:     p.ID,
		Component: s.process.Component,
		Function:  p.Function,
		Time:      time.Unix(0, int64(rec.Time)+s.clock),
		Stack:     s.stack(rec, st),
	}
	// 値は観測した関数のフレームだけ（0009 の案A）。DetailFull でも呼び出し元のフレームの値は記録しない。
	if v := st.prog.Values(rec.Frame, s.bias); v != nil {
		e.Values = []domain.FrameValues{*v}
	}
	if g, ok := st.prog.Goroutine(rec.Frame); ok {
		e.Goroutine = domain.GoroutineID(g)
	}
	if len(p.Extract) > 0 {
		e.Extracted = make(map[string]string, len(p.Extract))
		for i, x := range p.Extract {
			e.Extracted[x.Name] = extracted[i]
		}
	}
	return e, true
}

// stack は記録のスタックを関数とソースの位置に直す。入口と戻りでは、フレームポインタをたどったスタックに
// 呼び出し元が抜けるので、スタックポインタから読んだ戻り番地を2段目に足す。
func (s *session) stack(rec uprobe.Record, st site) []domain.Frame {
	p := st.probe
	pcs := rec.Stack
	if len(pcs) == 0 {
		pcs = []uint64{rec.IP}
	}
	// カーネルがもう戻り番地を2段目に入れたなら足さない（入口で、同じ呼び出しの行から直接の再帰をしているときは、
	// 修正のないカーネルでも同じ番地が並ぶので1段少なく見える）。
	if rec.RetAddr != 0 && !(st.pushAt && len(pcs) > 1 && pcs[1] == rec.RetAddr) {
		pcs = append([]uint64{pcs[0], rec.RetAddr}, pcs[1:]...)
	}
	frames := make([]domain.Frame, 0, len(pcs))
	for i, pc := range pcs {
		addr := pc - s.bias
		if i > 0 {
			addr-- // 戻り番地は呼び出しの次の命令なので、呼び出しの命令の行にする
		}
		fr, _ := s.bin.PCToFrame(addr)
		frames = append(frames, domain.Frame{Function: fr.Function, File: sourcepath.Rel(s.root, fr.File), Line: fr.Line})
	}
	// 先頭は観測した関数のフレーム。行の観測では、定義の File と Line で表す（port.TraceSession.Events）。
	frames[0].Function = p.Function
	if p.Point() == domain.ProbeLine {
		frames[0].File, frames[0].Line = p.File, p.Line
	}
	if in := st.inlined; in != nil {
		// 番地は呼び出し側の本体にあるので、埋め込んだ側の段（入れ子なら内側から順に）を2段目から足す。その先は
		// いちばん外の本体の呼び出し元。
		calls := make([]domain.Frame, len(in.Calls))
		for i, c := range in.Calls {
			calls[i] = domain.Frame{Function: c.Function, File: sourcepath.Rel(s.root, c.File), Line: c.Line}
		}
		frames = append(frames[:1], append(calls, frames[1:]...)...)
	}
	return frames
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

// flushLost は、捨てた数を Lost のイベントで送り、送れたら true を返す。force なら、満杯でも古いイベントを
// 1つずつ取り出して捨て、その分も数えて必ず送る（チャネルを閉じる前に使う）。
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

// shapeName は、型引数のある関数の名前（pkg.(*Typed[string]).Add）を、Go のコンパイラが本体を置く形の関数の名前
// （pkg.(*Typed[go.shape.string]).Add）に直す。同じ形の型（type X string など）を引数にした呼び出しも同じ関数を
// 通るので、行の観測はそれらでも出る（Delve も同じ）。形を名前だけで決められるのは、型引数が言語に組み込みの型と
// ポインタのときだけ。それ以外の型引数を含むときは false を返す。
func shapeName(name string) (string, bool) {
	open := strings.IndexByte(name, '[')
	end := strings.LastIndexByte(name, ']')
	if open < 0 || end < open {
		return "", false
	}
	args := strings.Split(name[open+1:end], ",")
	for i, a := range args {
		if !strings.HasPrefix(a, "*") && !predeclared[a] {
			return "", false
		}
		args[i] = "go.shape." + a
	}
	return name[:open+1] + strings.Join(args, ",") + name[end:], true
}

var predeclared = map[string]bool{
	"bool": true, "string": true, "int": true, "int8": true, "int16": true, "int32": true, "int64": true,
	"uint": true, "uint8": true, "uint16": true, "uint32": true, "uint64": true, "uintptr": true,
	"float32": true, "float64": true, "complex64": true, "complex128": true, "byte": true, "rune": true,
}
