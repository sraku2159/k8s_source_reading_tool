//go:build linux

package ebpf

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/lossy"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/sourcepath"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/expr"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/space"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/uprobe"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// pollInterval は、ring buffer を見に行く間隔。カーネルのプログラムは読み手を起こさないので（実験 0012 の提案の1）、
// イベントはこの間隔だけ遅れて届く。
const pollInterval = 10 * time.Millisecond

// session は port.TraceSession を満たす。
//
// ring buffer を読み、イベントを送るのは run の goroutine たちだけ（ring buffer を読む goroutine と、イベントに直して
// 送る goroutine。run を見る）。SetProbes は番地ごとの読む手順を置き換えて uprobe を付け直すだけで、対象を
// 止めない。記録は観測の番号（site の番号）で、置いた観測を引く。
type session struct {
	process domain.Process
	path    string
	bin     *binfo.Binary
	objs    *uprobe.Objects
	how     uprobe.Method
	root    string
	bias    uint64
	spaces  space.Classifier // 値の空間を決める
	mem     io.Closer        // spaces が読む対象のメモリ。Detach で閉じる
	clock   int64            // CLOCK_MONOTONIC のナノ秒に足すと壁時計になる差
	events  chan domain.TracerEvent

	// mu は SetProbes と Detach を1つずつにする。slots、links、next は mu を持って触る。
	mu       sync.Mutex
	detached bool
	slots    map[uint64][]uint32 // 実行時の番地から、置いた観測の番号（idx の順）
	links    map[uint64]io.Closer
	next     uint32

	// sites は観測の番号から置いた観測を引く。今の置き方と、1つ前の置き方の番号を持つ（置き換えの直前に
	// ring buffer に入った記録も、イベントにする）。記録をイベントに直す goroutine が読み、SetProbes が書く。
	sitesMu sync.RWMutex
	sites   map[uint32]site
	prev    map[uint32]site

	// out は、読み手の遅れで捨てた数を数えて Lost で知らせる送り手。decode の goroutine だけが触る。
	out *lossy.Sender[domain.TracerEvent]
	// kernLost は、カーネルが ring buffer に書けずに数えた数のうち、捨てた数に足したもの。read の goroutine だけが触る。
	kernLost uint64
	// decodeWorkers は、記録をイベントに直す goroutine の数（Config.DecodeWorkers）。
	decodeWorkers int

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

// lookupError は、関数が見つからない誤りを定義の誤りとして domain.ErrInvalidArgument も包む。
func (s *session) lookupError(p domain.Probe, err error) error {
	if errors.Is(err, binfo.ErrNotFound) {
		return fmt.Errorf("ebpf: probe %q: %w (%w)", p.ID, err, domain.ErrInvalidArgument)
	}
	return fmt.Errorf("ebpf: probe %q: %w", p.ID, err)
}

// resolveFile は、行の観測の File（リポジトリからの相対パス）を、デバッグ情報にあるソースの絶対パスに直す。
// ルートの下の絶対パスがあればそれを、なければ末尾が File と一致するパスが1つだけのときにそれを使う（Delve の
// 実装と同じ決め方）。File のパスがデバッグ情報になければ、同じファイルの別のパス（debugPaths）で探す。
func (s *session) resolveFile(p domain.Probe) (string, error) {
	file, err := domain.CleanRepoPath(p.File)
	if err != nil || file != p.File {
		return "", fmt.Errorf("ebpf: probe %q: file %q must be a clean path relative to the repository: %w", p.ID, p.File, domain.ErrInvalidArgument)
	}
	for _, name := range debugPaths(file) {
		matches := s.bin.SourceFiles(name)
		if want := sourcepath.Abs(s.root, name); slices.Contains(matches, want) {
			return want, nil
		}
		switch len(matches) {
		case 0:
		case 1:
			return matches[0], nil
		default:
			return "", fmt.Errorf("ebpf: probe %q: %s matches %d sources %v: %w", p.ID, name, len(matches), matches, domain.ErrInvalidArgument)
		}
	}
	return "", fmt.Errorf("ebpf: probe %q: %s is not in the debug information of process %d: %w", p.ID, file, s.process.PID, domain.ErrInvalidArgument)
}

// debugPaths は、リポジトリのファイル file が、デバッグ情報に書かれうるパスを、試す順に返す。Kubernetes の
// vendor/k8s.io/client-go などは staging/src の下へのシンボリックリンクで、go.work のない v1.29 以前のビルドは、
// staging のファイルのパスをリンクの側（vendor の下）で書く。純粋な関数。
func debugPaths(file string) []string {
	if rest, ok := strings.CutPrefix(file, "staging/src/"); ok {
		return []string{file, "vendor/" + rest}
	}
	return []string{file}
}

// apply は、置いた観測をすべて外してから plan を置く。番地ごとに読む手順を先に置き、それから uprobe を付ける
// （付けた直後の発火でも手順が見つかるように）。
func (s *session) apply(plan []planned) error {
	sites := make(map[uint32]site, len(plan))
	if err := s.removeAll(sites); err != nil {
		return err
	}
	if err := s.setSteps(plan, sites); err != nil {
		return err
	}
	return s.attach(plan)
}

// removeAll は、付けた uprobe と、番地ごとに置いた読む手順をすべて外し、引けるイベントの番号を sites に差し替える
// （それまでのものは prev に残す）。外すのに失敗しても最後まで外し、最初のエラーを返す。
func (s *session) removeAll(sites map[uint32]site) error {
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
	s.sitesMu.Lock()
	s.prev, s.sites = s.sites, sites
	s.sitesMu.Unlock()
	if firstErr != nil {
		return fmt.Errorf("ebpf: remove probes: %w", firstErr)
	}
	return nil
}

// setSteps は、plan の観測ごとに番号を振って sites に入れ、番地ごとの読む手順を置く。
func (s *session) setSteps(plan []planned, sites map[uint32]site) error {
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
	return nil
}

// attach は、plan の番地ごとに uprobe を1つ付ける。同じ番地に付いていれば付けない。
func (s *session) attach(plan []planned) error {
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
			return fmt.Errorf("ebpf: attach probe %q at %#x of process %d: %w", x.site.probe.ID, x.addr, s.process.PID, withReason(err))
		}
		s.links[ip] = l
	}
	return nil
}

// Events は port.TraceSession を満たす。
func (s *session) Events() <-chan domain.TracerEvent { return s.events }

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
	_ = s.mem.Close() // 読むだけのファイルなので、閉じる誤りは取り外しの結果にしない
	<-s.done
	s.bin.Close()
	return firstErr
}

// run は、Detach まで ring buffer の記録をイベントにして送る。Detach のあとは、残った記録を読み切ってから終わる。
//
// ring buffer を読む goroutine（read）と、記録をイベントに直して送る goroutine（decode）を分ける。記録をイベントに
// 直す処理（値の読み解き、スタックの関数と行）は、DetailFull で1件あたり十数マイクロ秒かかり、読む処理の約8倍重い
// （実験 0028）。
// 同じ goroutine でやると、そのあいだ ring buffer が空かず、カーネルが書けずに捨てる。分けて、イベントに直す処理を
// decodeWorkers 個の goroutine で並べる。
func (s *session) run() {
	batches := make(chan batch, queuedBatches)
	go s.read(batches)
	s.decode(batches)
}

// batch は、read が ring buffer から読んだ記録のかたまり。lost[i] は recs[i] より前に捨てた数、tail は最後の記録の
// あとに捨てた数（カーネルが書けずに数えた数と、形の合わない記録の数）。
type batch struct {
	recs []uprobe.Record
	lost []int
	tail int
	size int // recs の Size の合計
}

func (b *batch) empty() bool { return len(b.recs) == 0 && b.tail == 0 }

const (
	// maxBatch と maxBatchBytes は、read が1つのかたまりにまとめる記録の数と、データのバイト数（uprobe.Record.Size）
	// の上限。どちらかに達したら区切る。
	maxBatch      = 1024
	maxBatchBytes = 1 << 20
	// queuedBatches は、read が decode に渡して待たせておけるかたまりの数。decode が遅れて溜まりきると、read は
	// 待ち、ring buffer が空かずにカーネルが捨てる（捨てた数は Lost のイベントで知らせる）。Go の側で溜める記録の
	// データは、読んでいる途中と読み解いている途中のかたまりを含めて (queuedBatches+2)*maxBatchBytes（6MB）ほどまで
	// （ring buffer の 16MB とは別）。
	queuedBatches = 4
)

// read は、Detach まで ring buffer の記録を読み、かたまりにして batches に送る。Detach のあとは、残った記録を
// 読み切ってから batches を閉じる。カーネルが捨てた数は記録を1件読むごとに見て、捨てた位置を記録の並びの中に残す
// （捨てた位置に Lost のイベントを流すため。分ける前と同じ位置）。
func (s *session) read(batches chan<- batch) {
	defer close(batches)
	var b batch
	send := func() {
		if !b.empty() {
			batches <- b
		}
		b = batch{}
	}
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
		b.tail += s.kernelLost()
		switch {
		case err == nil:
			b.recs, b.lost, b.tail, b.size = append(b.recs, rec), append(b.lost, b.tail), 0, b.size+rec.Size()
			if len(b.recs) >= maxBatch || b.size >= maxBatchBytes {
				send()
			}
		case errors.Is(err, os.ErrDeadlineExceeded):
			send()
			if stopping {
				return
			}
		case stopping || errors.Is(err, os.ErrClosed):
			send()
			return
		default:
			// 形の合わない記録は1件の観測として数え、捨てる。
			b.tail++
		}
	}
}

// decoded は、記録をイベントに直した結果。ok が false なら、イベントにしない記録（event を見る）。
type decoded struct {
	e  domain.Event
	ok bool
}

// decode は、batches のかたまりを、記録の順にイベントに直して送る。batches が閉じたら、捨てた数を知らせてから
// チャネルを閉じる。
func (s *session) decode(batches <-chan batch) {
	defer close(s.done)
	defer close(s.events)
	defer s.out.Flush()
	for b := range batches {
		ds := mapInOrder(b.recs, s.decodeWorkers, func(r uprobe.Record) decoded {
			e, ok := s.event(r)
			return decoded{e, ok}
		})
		for i, d := range ds {
			s.out.Drop(b.lost[i])
			if d.ok {
				s.out.Send(domain.TracedEvent(d.e))
			}
		}
		s.out.Drop(b.tail)
	}
}

// kernelLost は、カーネルが ring buffer に書けずに数えた数のうち、前に呼んだときから増えた分を返す。
func (s *session) kernelLost() int {
	n, err := s.objs.Lost()
	if err != nil || n <= s.kernLost {
		return 0
	}
	d := n - s.kernLost
	s.kernLost = n
	return int(d)
}

// event は記録をイベントに直す。置いた観測が見つからないか、条件に合わなければ false。並行に呼んでよい。
func (s *session) event(rec uprobe.Record) (domain.Event, bool) {
	st, ok := s.site(rec.Probe)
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
		Stack:     stack(rec, st, s.bias, s.root, s.bin),
		Extracted: extractedByName(p.Extract, extracted),
	}
	// 値は観測した関数のフレームだけ（0009 の案A）。DetailFull でも呼び出し元のフレームの値は記録しない。
	if v := st.prog.Values(rec.Frame, s.bias, s.spaces); v != nil {
		e.Values = []domain.FrameValues{*v}
	}
	if g, ok := st.prog.Goroutine(rec.Frame); ok {
		e.Goroutine = domain.GoroutineID(g)
	}
	return e, true
}

// site は観測の番号から置いた観測を引く。今の置き方になければ、1つ前の置き方から引く。
func (s *session) site(idx uint32) (site, bool) {
	s.sitesMu.RLock()
	defer s.sitesMu.RUnlock()
	if st, ok := s.sites[idx]; ok {
		return st, true
	}
	st, ok := s.prev[idx]
	return st, ok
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
