//go:build linux && (amd64 || arm64)

package forksnap

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/internal/queue"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/loadbias"
)

// cloneFlags はスナップショットを作る clone の引数。CLONE_PARENT で子プロセスの親を対象の親にし（対象の子のゾンビにしない）、
// 終わったときに親へ SIGCHLD を送る（ptrace には PTRACE_EVENT_FORK として届く）。arm64 には fork の syscall がないので、どちらの
// CPU でも clone を使う。CLONE_FILES は付けない（子プロセスが閉じるファイルは、子プロセスの分だけ。closeFiles）。
const cloneFlags = unix.CLONE_PARENT | uint64(unix.SIGCHLD)

// traceOptions は、対象のスレッドに付ける ptrace のオプション。
const traceOptions = unix.PTRACE_O_TRACECLONE | unix.PTRACE_O_TRACEFORK | unix.PTRACE_O_TRACEVFORK | unix.PTRACE_O_TRACEEXEC

// pollInterval は、SIGCHLD を取りこぼしたときのための見回りの間隔。
const pollInterval = 20 * time.Millisecond

// Session は、1つのプロセスに付けた ptrace。作るのは Start。
type Session struct {
	reqs   chan request
	done   chan struct{}
	err    error // done が閉じたあとに読む
	hits   *queue.Queue[Hit]
	closed sync.Once
}

type request struct {
	run   func(*tracer) error
	close bool
	reply chan error
}

// Start は、プロセス pid のすべてのスレッドに ptrace を付ける。binary はそのプロセスのバイナリ（アドレスを引く）。
// スナップショットを取る関数は SetFunctions で置く。使い終わったら Close する（int3 を残したまま終わると、対象は SIGTRAP で落ちる）。
func Start(ctx context.Context, pid int, binary string, opts Options) (*Session, error) {
	syms, err := openSymbols(binary)
	if err != nil {
		return nil, err
	}
	bias, err := loadbias.Of(pid, binary)
	if err != nil {
		syms.close()
		return nil, err
	}
	s := &Session{reqs: make(chan request), done: make(chan struct{}), hits: queue.New[Hit]()}
	started := make(chan error, 1)
	go func() {
		// ptrace の要求は、アタッチしたスレッドからしか出せない。
		runtime.LockOSThread()
		defer syms.close()
		t := &tracer{pid: pid, syms: syms, bias: bias, opts: opts, hits: s.hits,
			threads: map[int]bool{}, bps: map[uint64]*breakpoint{}, placed: map[uint64]bool{}}
		s.err = t.run(started, s.reqs)
		s.hits.Close()
		close(s.done)
	}()
	select {
	case err := <-started:
		if err != nil {
			<-s.done
			return nil, err
		}
		return s, nil
	case <-ctx.Done():
		// アタッチの途中で抜けても、アタッチが終わったら外す。
		go func() {
			if <-started == nil {
				s.Close(context.Background())
			}
		}()
		return nil, ctx.Err()
	}
}

// SetFunctions は、スナップショットを作る関数を targets に置き換える（入れ替えのあいだ止まるのは1スレッドだけ）。
// バイナリに本体のない関数があれば binfo.ErrNotFound を、上限が 1 未満なら domain.ErrInvalidArgument を包んで、
// 何も変えずに返す。上限に達している関数には int3 を置かない。
func (s *Session) SetFunctions(ctx context.Context, targets []Target) error {
	limits, err := validTargets(targets)
	if err != nil {
		return err
	}
	return s.do(ctx, request{run: func(t *tracer) error {
		names := make([]string, 0, len(limits))
		for name := range limits {
			names = append(names, name)
		}
		addrs, err := t.syms.entries(names)
		if err != nil {
			return err
		}
		t.quota = t.quota.withLimits(limits)
		return t.withStopped(func(tid int) error { return t.setBreakpoints(tid, t.quota.armable(addrs)) })
	}})
}

// Hits は、当たるたびに1つ届く。Close するか対象が終わると閉じる。子プロセスを捨てるのは受け取った側なので、閉じるまで
// 読み続けること。
func (s *Session) Hits() <-chan Hit { return s.hits.Out() }

// Done は、ptrace が外れると閉じる（Close したか、対象が終わったか）。
func (s *Session) Done() <-chan struct{} { return s.done }

// Err は、Done が閉じたあとに、外れた理由を返す。Close で外れたときは nil。
func (s *Session) Err() error {
	select {
	case <-s.done:
		return s.err
	default:
		return nil
	}
}

// Close は、int3 をすべて元の命令に戻し、すべてのスレッドから外れる。作ったスナップショットは残す。対象がもう終わっていたとき、
// 2回目以降は何もしない。
func (s *Session) Close(ctx context.Context) error {
	var err error
	s.closed.Do(func() {
		select {
		case <-s.done:
			return
		default:
		}
		err = s.do(ctx, request{close: true})
		if errors.Is(err, ErrClosed) || errors.Is(err, errTargetExited) {
			err = nil
		}
	})
	return err
}

func (s *Session) do(ctx context.Context, r request) error {
	r.reply = make(chan error, 1)
	select {
	case s.reqs <- r:
	case <-s.done:
		if s.err != nil {
			return s.err
		}
		return ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-r.reply:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// errNewProgram は、対象が exec で別のプログラムを始めたこと。置いたアドレスが合わなくなるので、もう追えない。
var errNewProgram = errors.New("forksnap: target executed a new program")

// breakpoint は置いた int3 の1つ。
type breakpoint struct {
	function string
	orig     []byte
}

// tracer は ptrace のループの状態。ループの goroutine（OS スレッドに固定）だけが触る。
type tracer struct {
	pid  int
	syms *symbols
	bias uint64
	opts Options
	hits *queue.Queue[Hit]

	threads map[int]bool
	bps     map[uint64]*breakpoint // 実行中のアドレスから
	placed  map[uint64]bool        // 一度でも int3 を置いたアドレス（外したあとに届いた当たりを見分ける）
	pending map[int]syscall.Signal // 止まっているスレッドに届いた、続けさせるときに渡すシグナル
	taken   map[int]Hit            // 止まっているスレッドの当たり。続けさせるか外したあとで知らせる（notify）
	quota   quota                  // 関数ごとのスナップショットの上限と作った数（上限は SetFunctions で置き換える）
}

func (t *tracer) run(started chan<- error, reqs <-chan request) error {
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGCHLD)
	defer signal.Stop(sigs)
	t.pending, t.taken = map[int]syscall.Signal{}, map[int]Hit{}
	if err := t.attach(); err != nil {
		t.detachAll()
		started <- err
		return err
	}
	started <- nil
	tick := time.NewTicker(pollInterval)
	defer tick.Stop()
	for {
		select {
		case r := <-reqs:
			if r.close {
				err := t.withStopped(func(tid int) error { return t.setBreakpoints(tid, nil) })
				t.detachAll()
				r.reply <- err
				return nil
			}
			err := r.run(t)
			r.reply <- err
			if errors.Is(err, errNewProgram) {
				return err
			}
		case <-sigs:
		case <-tick.C:
		}
		if err := t.drain(); err != nil {
			if errors.Is(err, unix.ESRCH) && t.targetGone() {
				return errTargetExited
			}
			return err
		}
	}
}

// targetGone は、止めていたスレッドがなくなったのが、対象が終わったからかを返す。当たりの途中で対象が SIGKILL で終わると、終わりの
// 知らせ（wait4）より先に、ptrace の操作が ESRCH で失敗する。区別しないと、対象が終わっただけなのに、ヘルパーが壊れたことになる。
func (t *tracer) targetGone() bool {
	for deadline := time.Now().Add(exitWait); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if st, err := readStatus(t.pid); err != nil || st.exited {
			return err == nil
		}
	}
	return false
}

// exitWait は、スレッドがなくなった対象が終わるのを待つ上限。
const exitWait = time.Second

// attach は、プロセスのすべてのスレッドに PTRACE_SEIZE で付く。付けているあいだに増えたスレッドも、もう一度
// 読んで付ける（付いたあとに増えたスレッドは PTRACE_O_TRACECLONE で自動で付く）。
func (t *tracer) attach() error {
	for {
		ents, err := os.ReadDir(fmt.Sprintf("/proc/%d/task", t.pid))
		if err != nil {
			return fmt.Errorf("forksnap: %w", err)
		}
		added := 0
		for _, e := range ents {
			tid, err := strconv.Atoi(e.Name())
			if err != nil || t.threads[tid] {
				continue
			}
			if err := seize(tid, traceOptions); err != nil {
				st, serr := readStatus(tid)
				if serr != nil {
					return errors.Join(fmt.Errorf("forksnap: seize %d: %w", tid, err), serr)
				}
				if st.exited {
					continue // 読んだあとに終わったスレッド
				}
				if st.tracer != unix.Gettid() {
					return fmt.Errorf("forksnap: seize %d: %w", tid, err)
				}
				// 付けたスレッドが作ったので、もう自動で付いている。
			}
			t.threads[tid] = true
			added++
		}
		if added == 0 {
			return nil
		}
	}
}

// threadStatus は、/proc のスレッドの状態から読むもの。
type threadStatus struct {
	exited  bool
	tracer  int       // ptrace で付いているスレッド。付いていなければ 0
	pending signalSet // スレッドに届いて、まだ渡していないシグナル
	blocked signalSet // スレッドがブロックしているシグナル
}

func readStatus(tid int) (threadStatus, error) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", tid))
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, unix.ESRCH) {
		return threadStatus{exited: true}, nil
	}
	if err != nil {
		return threadStatus{}, fmt.Errorf("forksnap: %w", err)
	}
	var st threadStatus
	for l := range strings.Lines(string(b)) {
		name, value, _ := strings.Cut(l, ":")
		value = strings.TrimSpace(value)
		switch name {
		case "State":
			st.exited = strings.HasPrefix(value, "Z") || strings.HasPrefix(value, "X")
		case "TracerPid":
			st.tracer, err = strconv.Atoi(value)
		case "SigPnd":
			st.pending, err = parseSignals(value)
		case "SigBlk":
			st.blocked, err = parseSignals(value)
		}
		if err != nil {
			return threadStatus{}, fmt.Errorf("forksnap: status of %d: %w", tid, err)
		}
	}
	return st, nil
}

func parseSignals(hex string) (signalSet, error) {
	set, err := strconv.ParseUint(hex, 16, 64)
	return signalSet(set), err
}

// drain は、届いている停止をすべて処理する。各スレッドを WNOHANG で見る（wait4(-1) にすると、同じプロセスの
// ほかの子の終わりまで受け取ってしまう）。
func (t *tracer) drain() error {
	for {
		got := false
		for tid := range t.threads {
			var st unix.WaitStatus
			p, err := wait4(tid, &st, unix.WALL|unix.WNOHANG)
			if err != nil || p == 0 {
				if errors.Is(err, unix.ECHILD) {
					delete(t.threads, tid)
				}
				continue
			}
			got = true
			if err := t.handle(tid, st); err != nil {
				return err
			}
			if t.threads[tid] {
				if err := t.cont(tid); err != nil {
					return err
				}
			}
		}
		if len(t.threads) == 0 {
			return errTargetExited
		}
		if !got {
			return nil
		}
	}
}

func event(st unix.WaitStatus) int { return int(st>>16) & 0xff }

// handle は、スレッド tid の停止 st を1つ処理する。止まったままにするので、続けさせるのは呼んだ側（cont）。
func (t *tracer) handle(tid int, st unix.WaitStatus) error {
	switch {
	case st.Exited() || st.Signaled():
		delete(t.threads, tid)
		delete(t.pending, tid)
		return nil
	case !st.Stopped():
		return nil
	}
	switch event(st) {
	case unix.PTRACE_EVENT_CLONE:
		if msg, err := unix.PtraceGetEventMsg(tid); err == nil {
			t.threads[int(msg)] = true
		}
	case unix.PTRACE_EVENT_FORK, unix.PTRACE_EVENT_VFORK:
		// 対象が自分で作った子。int3 が残った子を外す前に元に戻す。
		if msg, err := unix.PtraceGetEventMsg(tid); err == nil {
			t.releaseForeign(int(msg))
		}
	case unix.PTRACE_EVENT_EXEC:
		return errNewProgram
	case unix.PTRACE_EVENT_STOP:
		// PTRACE_INTERRUPT の停止、新しいスレッドの最初の停止、グループの停止（ジョブ制御の停止は止めない）。
	case 0:
		sig := st.StopSignal()
		if sig == syscall.SIGTRAP {
			return t.trap(tid)
		}
		if sig != syscall.SIGSTOP {
			t.pending[tid] = sig
		}
	}
	return nil
}

// cont は、止まっているスレッド tid を続けさせ、預かっていたシグナルがあれば渡す。当たっていたら、続けさせてから知らせる。
func (t *tracer) cont(tid int) error {
	sig := t.pending[tid]
	delete(t.pending, tid)
	err := unix.PtraceCont(tid, int(sig))
	t.notify(tid)
	if err != nil && !errors.Is(err, unix.ESRCH) {
		return fmt.Errorf("forksnap: cont %d: %w", tid, err)
	}
	return nil
}

// notify は、スレッド tid の当たりのうち、まだ知らせていないものを知らせる。スレッドを続けさせるか外したあとで呼ぶ。止めたまま
// 知らせると、受け取った側がすぐにヘルパーを終わらせたとき、対象も落ちる（hit、#1042）。
func (t *tracer) notify(tid int) {
	h, ok := t.taken[tid]
	if !ok {
		return
	}
	delete(t.taken, tid)
	t.hits.Push(h)
	if afterNotify != nil {
		afterNotify()
	}
}

// trap は SIGTRAP の停止を処理する。置いている int3 ならスナップショットを取る。外した int3 に外す前に当たっていたなら、
// プログラムカウンタを戻して元の命令からやり直させる。
func (t *tracer) trap(tid int) error {
	var r unix.PtraceRegs
	if err := unix.PtraceGetRegs(tid, &r); err != nil {
		return nil // 終わったスレッド
	}
	addr := pc(&r) - trapAdvance
	if bp, ok := t.bps[addr]; ok {
		return t.hit(tid, r, addr, bp)
	}
	if t.placed[addr] {
		setPC(&r, addr)
		if err := unix.PtraceSetRegs(tid, &r); err != nil {
			return fmt.Errorf("forksnap: rewind %d: %w", tid, err)
		}
	}
	// 知らない SIGTRAP は渡さない（Go のプロセスは SIGTRAP で落ちる）。
	return nil
}

// hit は、スレッド tid が addr の int3 に当たったときにスナップショットを作り、元の命令を1つ進めて int3 を置き直す。
// スナップショットを作るときは、そのあいだスレッドのシグナルをブロックする（holdSignals）。届いたシグナルで clone が失敗したり、
// シグナルが届き続けて1命令も進まず、スレッドを長く止めたりしないようにするため（#956）。
//
// 当たりは、呼んだ側がスレッドを続けさせたあとで知らせる（notify）。ここから返ったとき、スレッドは1命令進めた SIGTRAP で止まって
// いる。ptrace を付けたヘルパーがこのまま終わると、カーネルはその SIGTRAP を対象に渡し（Linux v6.12 kernel/signal.c:2367、
// ptrace_stop と、2627、ptrace_signal）、Go のプロセスは落ちる。知らせる前にヘルパーが落ちたときに対象も落ちるのは、ptrace の
// 決まりなので避けられない。そのとき、作り終えていた子プロセスは、エージェントが捨てる（Options.OnFork）。
func (t *tracer) hit(tid int, regs unix.PtraceRegs, addr uint64, bp *breakpoint) error {
	start := time.Now()
	saved := regs
	setPC(&saved, addr)
	h := Hit{Function: bp.function, TID: tid, At: start, Goroutine: t.goroutine(tid, gPointer(&saved))}
	var err error
	if t.quota.exhausted(bp.function) {
		err = t.stepOver(tid, saved, addr, bp)
	} else {
		err = t.snapshotAndStep(&h, saved, addr, bp)
	}
	h.Paused = time.Since(start)
	if err != nil {
		// 子プロセスを作ったあとに対象が終わったなど。続けさせるスレッドはないので、ここで知らせる。知らせないと、子プロセスが
		// 止まったまま残り、対象が開いていたポートをふさぐ（#1048）。
		if h.Child != 0 {
			t.hits.Push(h)
		}
		return err
	}
	t.taken[tid] = h
	return nil
}

// snapshotAndStep は、当たったスレッド h.TID のシグナルをブロックして、スナップショットを作り（h.Child と h.Err に入れる）、
// 元の命令を1つ進める。ブロックしているあいだにヘルパーが落ちると、対象も終わる（holdSignals）。スレッドが元の命令に
// 戻れるうちは終わらせないよう、レジスタを clone のものに変えてからブロックする。
func (t *tracer) snapshotAndStep(h *Hit, saved unix.PtraceRegs, addr uint64, bp *breakpoint) error {
	if err := t.setCloneRegs(h.TID, saved); err != nil {
		return err
	}
	return holdSignals(h.TID, func(mask signalSet) error {
		h.Err = t.inject(h, saved, mask)
		if h.Child != 0 {
			t.quota = t.quota.counted(bp.function)
		}
		if afterInject != nil {
			afterInject(t.pid)
		}
		return t.stepOver(h.TID, saved, addr, bp)
	})
}

// stepOver は、当たったスレッドを当たった瞬間のレジスタに戻し、元の命令を1つ進めてから int3 を置き直す。
// 1命令進めるあいだ int3 は外れているので、ほかのスレッドがそのアドレスを通っても当たらない。
func (t *tracer) stepOver(tid int, saved unix.PtraceRegs, addr uint64, bp *breakpoint) error {
	if err := unix.PtraceSetRegs(tid, &saved); err != nil {
		return fmt.Errorf("forksnap: restore registers of %d: %w", tid, err)
	}
	if err := poke(tid, addr, bp.orig); err != nil {
		return err
	}
	if _, err := t.step(tid); err != nil {
		return err
	}
	if t.quota.exhausted(bp.function) {
		// 上限に達した。この関数の int3 をすべて外し、それからは止めない（ほかの本体の分も、このスレッドで書く）。
		delete(t.bps, addr)
		return t.removeFunction(tid, bp.function)
	}
	if _, still := t.bps[addr]; still {
		return poke(tid, addr, breakInsn)
	}
	return nil
}

// removeFunction は、関数 fn の int3 をすべて元の機械語に戻す（止まっているスレッド tid でメモリを書く）。
func (t *tracer) removeFunction(tid int, fn string) error {
	for addr, bp := range t.bps {
		if bp.function != fn {
			continue
		}
		if err := poke(tid, addr, bp.orig); err != nil {
			return err
		}
		delete(t.bps, addr)
	}
	return nil
}

// errRestartNoIntr は ERESTARTNOINTR。clone は、呼んだスレッドに届いているシグナルなどの割り込みがあると、子プロセスを作らずに
// これを返す（Linux v6.12 kernel/fork.c:2199-2201、copy_process）。ふだんはシグナルを渡したあとにカーネルが呼び直すので
// ユーザー空間には見えないが、1命令進めた停止では、呼び直す前の戻り値が見える（#556）。
const errRestartNoIntr = unix.Errno(513)

// cloneAttempts は、clone が errRestartNoIntr を返したときに呼び直す回数を含めた、呼ぶ回数の上限。hit はシグナルを
// ブロックしてから clone を呼ぶので、ふつうは1回で済む。呼び直すのは、ブロックできない割り込み（SIGSTOP や、カーネルが
// 内部の用事で起こすもの）に当たったとき。
const cloneAttempts = 3

// heldSignals は、当たったスレッドを1命令ずつ進めるあいだ、ブロックするシグナル。命令そのものが起こすものの
// ほかのすべて（SIGKILL と SIGSTOP は、カーネルが除く）。命令が起こすシグナルをブロックしていると、カーネルは対象の
// そのシグナルの処理をデフォルトに戻してしまう（Linux v6.12 kernel/signal.c:1337-1343、force_sig_info_to_task）。
// 1命令進めた停止も、命令が起こす SIGTRAP になる。
var heldSignals = ^signalsOf(unix.SIGTRAP, unix.SIGSEGV, unix.SIGBUS, unix.SIGFPE, unix.SIGILL, unix.SIGSYS)

// beforeClone は、テストが clone の直前にシグナルを送るためのもの。ふだんは nil。
var beforeClone func(pid, tid int)

// afterHold は、テストが、シグナルをブロックした直後にヘルパーを終わらせるためのもの。ふだんは nil。
var afterHold func()

// beforePrepare は、テストが、子プロセスの準備を始める直前に、子プロセスを終わらせるためのもの。ふだんは nil。
var beforePrepare func(child int)

// afterInject は、テストが、子プロセスを作り終えた直後に対象かヘルパーを終わらせるためのもの。ふだんは nil。
var afterInject func(pid int)

// afterNotify は、テストが、当たりを知らせた直後のヘルパーを、そこで待たせるためのもの。ふだんは nil。
var afterNotify func()

// beforeDetach は、テストが、外すために止めたスレッドにシグナルを残すためのもの。ふだんは nil。
var beforeDetach func(pid, tid int)

// inject は、当たって止まっているスレッド h.TID に clone を実行させてスナップショットを作り、pid を h.Child に入れる。子プロセスは、
// 当たった瞬間のレジスタと命令に戻して、止めたまま外す。mask は、当たった瞬間にスレッドがブロックしていたシグナル。
//
// 外す前に、子プロセスを知らせる（Options.OnFork）。外す前なら、ヘルパーが落ちると、カーネルが子プロセスも終わらせる（子プロセスは
// 対象のスレッドの PTRACE_O_EXITKILL を引き継ぐ。Linux v6.12 include/linux/ptrace.h:208-210、ptrace_init_task）。なので、
// どの時点でヘルパーが落ちても、ポートやメモリを持った子プロセスが、だれにも知られずに残ることはない。
func (t *tracer) inject(h *Hit, saved unix.PtraceRegs, mask signalSet) error {
	child, err := retryClone(func() (int, error) { return t.clone(h.TID, saved) })
	if err != nil {
		return err
	}
	h.Child = child
	if t.opts.OnFork != nil {
		t.opts.OnFork(*h)
	}
	if err := t.finishClone(h.TID, child, saved, mask); err != nil {
		abandonChild(child)
		return err
	}
	return nil
}

// abandonChild は、準備の途中の子プロセスを終わらせ、ptrace を付けた側として回収する。回収しないと、親のエージェントが
// 子プロセスを捨てるとき、ヘルパーが終わるまで wait4 が返らない。もう外れていれば、終わらせるだけ。
func abandonChild(child int) {
	if unix.Kill(child, unix.SIGKILL) != nil {
		return
	}
	for {
		var st unix.WaitStatus
		if _, err := wait4(child, &st, unix.WALL); err != nil || st.Exited() || st.Signaled() {
			return
		}
	}
}

// retryClone は、clone が errRestartNoIntr を返すあいだ、全部で cloneAttempts 回まで呼ぶ。ほかのエラーはすぐに返す。
func retryClone(clone func() (int, error)) (child int, err error) {
	for range cloneAttempts {
		if child, err = clone(); !errors.Is(err, errRestartNoIntr) {
			return child, err
		}
	}
	return 0, err
}

// clone は、止まっているスレッド tid に clone を1回実行させ、PTRACE_EVENT_FORK の停止で止まった子プロセスの pid を返す。
// clone が失敗したら、その errno を包んだエラーを返す。
func (t *tracer) clone(tid int, saved unix.PtraceRegs) (int, error) {
	if err := t.setCloneRegs(tid, saved); err != nil {
		return 0, err
	}
	if beforeClone != nil {
		beforeClone(t.pid, tid)
	}
	st, err := t.step(tid)
	if err != nil {
		return 0, err
	}
	if event(st) != unix.PTRACE_EVENT_FORK {
		// clone が失敗した（メモリ不足、シグナルが届いていたなど）。戻り値は負の errno。
		var after unix.PtraceRegs
		if unix.PtraceGetRegs(tid, &after) == nil {
			if ret := int64(syscallRet(&after)); ret < 0 {
				return 0, fmt.Errorf("forksnap: clone: %w", unix.Errno(-ret))
			}
		}
		return 0, fmt.Errorf("forksnap: clone: no fork event (status %#x)", uint32(st))
	}
	msg, err := unix.PtraceGetEventMsg(tid)
	if err != nil {
		return 0, fmt.Errorf("forksnap: clone: %w", err)
	}
	return int(msg), nil
}

// setCloneRegs は、止まっているスレッド tid のレジスタを、次の1命令で clone を呼ぶものに変える。
func (t *tracer) setCloneRegs(tid int, saved unix.PtraceRegs) error {
	setupSyscall(&saved, t.syms.syscall+t.bias, unix.SYS_CLONE, cloneFlags, 0)
	if err := unix.PtraceSetRegs(tid, &saved); err != nil {
		return fmt.Errorf("forksnap: set registers: %w", err)
	}
	return nil
}

// finishClone は、PTRACE_EVENT_FORK で止まったスレッド tid に clone を終わらせ、子プロセス child を当たった瞬間の
// レジスタと、ブロックするシグナル mask に戻して外す。
func (t *tracer) finishClone(tid, child int, saved unix.PtraceRegs, mask signalSet) error {
	if _, err := t.step(tid); err != nil { // syscall を終わらせる
		return err
	}
	return t.prepareChild(child, saved, mask)
}

// prepareChild は、子プロセスの最初の停止を待ち、開いているファイルをすべて閉じさせ、レジスタとブロックするシグナルを当たった瞬間に
// 戻し（子プロセスは heldSignals を引き継いでいる）、子プロセスに残った int3 をすべて元の命令に戻して、止めたまま外す。
func (t *tracer) prepareChild(child int, saved unix.PtraceRegs, mask signalSet) error {
	if err := waitStopped(child); err != nil {
		return err
	}
	if beforePrepare != nil {
		beforePrepare(child)
	}
	if err := t.closeFiles(child, saved); err != nil {
		return err
	}
	if err := unix.PtraceSetRegs(child, &saved); err != nil {
		return fmt.Errorf("forksnap: child registers: %w", err)
	}
	if err := setBlockedSignals(child, mask); err != nil {
		return err
	}
	if err := t.restoreAll(child); err != nil {
		return err
	}
	return detachStopped(child)
}

// closeFiles は、最初の停止で止まっている子プロセス child に、対象から引き継いだファイルをすべて閉じさせる（close_range）。子プロセスは
// コアダンプを取り終えるまで残るので、開いたままだと、対象が先に終わったあとも待ち受けのポートをふさぎ、起動し直しが address already
// in use で失敗する。通信の相手や標準出力を読む側にも、対象が終わったことが伝わらない。対象の側は開いたまま変わらない（cloneFlags）。
// コアダンプはメモリとレジスタだけを読むので、閉じても中身は変わらない。
//
// close_range のないカーネル（Linux 5.9 より前）では閉じずに続ける。スナップショットは同じように読める。
func (t *tracer) closeFiles(child int, saved unix.PtraceRegs) error {
	defer delete(t.pending, child) // 子プロセスに届いたシグナルは、渡さずに捨てる
	at := t.syms.syscall + t.bias
	setupSyscall(&saved, at, unix.SYS_CLOSE_RANGE, 0, math.MaxUint32)
	if err := unix.PtraceSetRegs(child, &saved); err != nil {
		return fmt.Errorf("forksnap: child registers: %w", err)
	}
	// clone から戻る途中の子プロセスでは、1命令も実行しないうちに SIGTRAP の停止が来ることがある。命令を過ぎるまで進める。
	for range closeSteps {
		if _, err := t.step(child); err != nil {
			return err
		}
		var after unix.PtraceRegs
		if err := unix.PtraceGetRegs(child, &after); err != nil {
			return fmt.Errorf("forksnap: child registers: %w", err)
		}
		if pc(&after) != at {
			return nil
		}
	}
	return fmt.Errorf("forksnap: child %d did not run close_range", child)
}

// closeSteps は、closeFiles で子プロセスを進める回数の上限。
const closeSteps = 3

// releaseForeign は、対象が自分で作った子（exec の前の fork など）から int3 を消して外す。
func (t *tracer) releaseForeign(child int) {
	if waitStopped(child) != nil {
		return
	}
	_ = t.restoreAll(child)
	_ = unix.PtraceDetach(child)
}

func (t *tracer) restoreAll(pid int) error {
	for addr, bp := range t.bps {
		if err := poke(pid, addr, bp.orig); err != nil {
			return err
		}
	}
	return nil
}

// goroutine は、スレッドで動いている goroutine の ID を読む。読めなければ 0。
func (t *tracer) goroutine(tid int, g uint64) int64 {
	if t.syms.goid < 0 || g == 0 {
		return 0
	}
	buf := make([]byte, 8)
	if n, err := unix.PtracePeekData(tid, uintptr(g)+uintptr(t.syms.goid), buf); err != nil || n != 8 {
		return 0
	}
	var id int64
	for i := 7; i >= 0; i-- {
		id = id<<8 | int64(buf[i])
	}
	return id
}

// step は、スレッドを1命令進め、その SIGTRAP か ptrace のイベントまで待つ。途中で届いたほかのシグナルは、あとで
// 続けさせるときに渡す。
func (t *tracer) step(tid int) (unix.WaitStatus, error) {
	for {
		if err := unix.PtraceSingleStep(tid); err != nil {
			return 0, fmt.Errorf("forksnap: step %d: %w", tid, err)
		}
		var st unix.WaitStatus
		if _, err := wait4(tid, &st, unix.WALL); err != nil {
			return 0, fmt.Errorf("forksnap: step %d: %w", tid, err)
		}
		switch {
		case st.Exited() || st.Signaled():
			delete(t.threads, tid)
			return st, fmt.Errorf("forksnap: thread %d exited while stepping: %w", tid, unix.ESRCH)
		case !st.Stopped():
		case event(st) == unix.PTRACE_EVENT_STOP:
			// interrupt が頼んだときに、もうほかの停止で止まっていた。頼んだ停止が今ごろ来ただけで、命令は進んでいない。
		case event(st) != 0, st.StopSignal() == syscall.SIGTRAP:
			return st, nil
		default:
			t.pending[tid] = st.StopSignal()
		}
	}
}

// withStopped は、対象のスレッドを1つ止めて f を呼び、続けさせる（メモリを書き換えるには、止まったスレッドが要る）。
func (t *tracer) withStopped(f func(tid int) error) error {
	for tid := range t.threads {
		if err := t.interrupt(tid); err != nil {
			if errors.Is(err, errNewProgram) {
				return err // 前のプログラムのアドレスに書かない
			}
			if t.threads[tid] {
				_ = t.cont(tid)
			}
			continue // ほかのスレッドで試す
		}
		ferr := f(tid)
		if err := t.cont(tid); err != nil {
			return err
		}
		return ferr
	}
	return errTargetExited
}

// interrupt はスレッドを PTRACE_INTERRUPT で止める。先にほかの停止（スレッドを作った、int3 に当たったなど）が来たら、それを処理して
// 止めたままにする。カーネルは、どの停止でも、待っている PTRACE_INTERRUPT を取り消すので（Linux v6.12 kernel/signal.c:2300、
// ptrace_stop）、PTRACE_INTERRUPT の停止を待ち続けると終わらない。
func (t *tracer) interrupt(tid int) error {
	if err := unix.PtraceInterrupt(tid); err != nil {
		return err
	}
	return t.waitStop(tid)
}

// waitStop は、スレッドの次の停止を待って処理し、止めたままにする。
func (t *tracer) waitStop(tid int) error {
	var st unix.WaitStatus
	if _, err := wait4(tid, &st, unix.WALL); err != nil {
		delete(t.threads, tid)
		return err
	}
	if err := t.handle(tid, st); err != nil {
		return err
	}
	if !t.threads[tid] {
		return fmt.Errorf("forksnap: thread %d exited", tid)
	}
	return nil
}

// setBreakpoints は、置いている int3 を want に合わせる（止まっているスレッド tid でメモリを書く）。
// want はリンクしたときのアドレスから関数の名前。
func (t *tracer) setBreakpoints(tid int, want map[uint64]string) error {
	runAddr := make(map[uint64]string, len(want))
	for addr, name := range want {
		runAddr[addr+t.bias] = name
	}
	current := make(map[uint64]string, len(t.bps))
	for addr, bp := range t.bps {
		current[addr] = bp.function
	}
	d := diffBreakpoints(current, runAddr)
	for _, addr := range d.remove {
		if err := poke(tid, addr, t.bps[addr].orig); err != nil {
			return err
		}
		delete(t.bps, addr)
	}
	for addr, name := range d.rename {
		t.bps[addr].function = name
	}
	patches, err := readPatches(tid, d.add)
	if err != nil {
		return err
	}
	if len(patches) > 0 && t.opts.BeforePatch != nil {
		if err := t.opts.BeforePatch(patches); err != nil {
			return fmt.Errorf("forksnap: before patch: %w", err)
		}
	}
	for _, p := range patches {
		if err := poke(tid, p.Addr, breakInsn); err != nil {
			return err
		}
		t.bps[p.Addr] = &breakpoint{function: runAddr[p.Addr], orig: p.Orig}
		t.placed[p.Addr] = true
	}
	return nil
}

// readPatches は、addrs のそれぞれで int3 が上書きする元の機械語を、止まっているスレッド tid で読む。
func readPatches(tid int, addrs []uint64) ([]Patch, error) {
	patches := make([]Patch, 0, len(addrs))
	for _, addr := range addrs {
		orig := make([]byte, len(breakInsn))
		if _, err := unix.PtracePeekData(tid, uintptr(addr), orig); err != nil {
			return nil, fmt.Errorf("forksnap: read %#x: %w", addr, err)
		}
		patches = append(patches, Patch{Addr: addr, Orig: orig})
	}
	return patches, nil
}

// detachAll は、すべてのスレッドを止めてから外す。止めるのを待つあいだに増えたスレッドも、残らないように外す。
func (t *tracer) detachAll() {
	for len(t.threads) > 0 {
		for tid := range t.threads {
			if t.interrupt(tid) == nil {
				if beforeDetach != nil {
					beforeDetach(t.pid, tid)
				}
				t.settleTrap(tid)
			}
			if t.threads[tid] {
				_ = detachWithSignal(tid, t.pending[tid])
			}
			t.notify(tid)
			delete(t.threads, tid)
			delete(t.pending, tid)
		}
	}
}

// settleTrap は、止まっているスレッド tid に、int3 に当たった SIGTRAP が残っていれば受け取り、元の命令に戻す。カーネルは
// PTRACE_INTERRUPT の停止を、命令が起こしたシグナルより先に知らせるので（Linux v6.12 kernel/signal.c:2768-2796、get_signal）、
// 残したまま外すと対象が SIGTRAP で落ちる。
func (t *tracer) settleTrap(tid int) {
	for {
		st, err := readStatus(tid)
		// ブロックしている SIGTRAP は、int3 のものではなく（カーネルがブロックを解く）、続けさせても届かない。
		if err != nil || st.pending&^st.blocked&signalsOf(syscall.SIGTRAP) == 0 {
			return
		}
		if t.cont(tid) != nil || t.waitStop(tid) != nil {
			return
		}
	}
}

func poke(pid int, addr uint64, b []byte) error {
	if _, err := unix.PtracePokeData(pid, uintptr(addr), b); err != nil {
		return fmt.Errorf("forksnap: write %#x in %d: %w", addr, pid, err)
	}
	return nil
}

func wait4(pid int, st *unix.WaitStatus, opts int) (int, error) {
	for {
		p, err := unix.Wait4(pid, st, opts, nil)
		if !errors.Is(err, unix.EINTR) {
			return p, err
		}
	}
}

// waitStopped は、ptrace で付いた子の最初の停止まで待つ。
func waitStopped(pid int) error {
	for {
		var st unix.WaitStatus
		if _, err := wait4(pid, &st, unix.WALL); err != nil {
			return fmt.Errorf("forksnap: wait child %d: %w", pid, err)
		}
		if st.Stopped() {
			return nil
		}
		if st.Exited() || st.Signaled() {
			return fmt.Errorf("forksnap: child %d exited", pid)
		}
	}
}

// detachStopped は、子を止めたまま（グループの停止のまま）外す。最初の停止は ptrace のイベントの停止で、そこで
// PTRACE_DETACH にシグナルを渡しても無視される（子は動き出す）。そこで先に SIGSTOP を送っておき、続けさせて
// （ユーザーの命令を1つも実行する前に）シグナルを渡す停止を受け、そこで SIGSTOP を渡して外す。
func detachStopped(child int) error {
	if err := unix.Tgkill(child, child, unix.SIGSTOP); err != nil {
		return fmt.Errorf("forksnap: stop child %d: %w", child, err)
	}
	if err := unix.PtraceCont(child, 0); err != nil {
		return fmt.Errorf("forksnap: child %d: %w", child, err)
	}
	for {
		var st unix.WaitStatus
		if _, err := wait4(child, &st, unix.WALL); err != nil {
			return fmt.Errorf("forksnap: child %d: %w", child, err)
		}
		if st.Exited() || st.Signaled() {
			return fmt.Errorf("forksnap: child %d exited", child)
		}
		if st.Stopped() && event(st) == 0 && st.StopSignal() == syscall.SIGSTOP {
			return detachWithSignal(child, unix.SIGSTOP)
		}
		if err := unix.PtraceCont(child, 0); err != nil {
			return fmt.Errorf("forksnap: child %d: %w", child, err)
		}
	}
}

// detachWithSignal は PTRACE_DETACH でシグナルを渡して外す（unix.PtraceDetach はシグナルを渡さない）。
func detachWithSignal(pid int, sig syscall.Signal) error {
	_, _, e := unix.Syscall6(unix.SYS_PTRACE, unix.PTRACE_DETACH, uintptr(pid), 0, uintptr(sig), 0, 0)
	if e != 0 {
		return fmt.Errorf("forksnap: detach %d: %w", pid, e)
	}
	return nil
}

// signalSet は、カーネルの sigset_t。シグナル n は、下から数えて n 番目のビット。
type signalSet uint64

func signalsOf(sigs ...syscall.Signal) signalSet {
	var set signalSet
	for _, sig := range sigs {
		set |= 1 << (sig - 1)
	}
	return set
}

// holdSignals は、止まっているスレッド tid のシグナルをブロックして（heldSignals）f を呼び、終わったら元に戻す。f には、元の
// ブロックするシグナルを渡す。そのあいだに届いたシグナルは、カーネルが預かり、戻したあとで対象に渡す。
//
// ブロックしているあいだにこのプロセス（ヘルパー）が落ちたら、カーネルが対象を終わらせる（PTRACE_O_EXITKILL）。スレッドが
// シグナルを受け取れないまま、対象が動き続けることがないようにするため。
func holdSignals(tid int, f func(mask signalSet) error) error {
	mask, err := blockedSignals(tid)
	if err != nil {
		return err
	}
	if err := setOptions(tid, traceOptions|unix.PTRACE_O_EXITKILL); err != nil {
		return err
	}
	if err := setBlockedSignals(tid, heldSignals|mask); err != nil {
		return errors.Join(err, setOptions(tid, traceOptions))
	}
	if afterHold != nil {
		afterHold()
	}
	return errors.Join(f(mask), setBlockedSignals(tid, mask), setOptions(tid, traceOptions))
}

func setOptions(tid, opts int) error {
	if err := unix.PtraceSetOptions(tid, opts); err != nil {
		return fmt.Errorf("forksnap: set the ptrace options of %d: %w", tid, err)
	}
	return nil
}

// blockedSignals は、止まっているスレッド tid がブロックしているシグナルを読む。
func blockedSignals(tid int) (signalSet, error) {
	var set signalSet
	if err := ptraceSignalMask(unix.PTRACE_GETSIGMASK, tid, &set); err != nil {
		return 0, fmt.Errorf("forksnap: read the signal mask of %d: %w", tid, err)
	}
	return set, nil
}

// setBlockedSignals は、止まっているスレッド tid がブロックするシグナルを set にする。
func setBlockedSignals(tid int, set signalSet) error {
	if err := ptraceSignalMask(unix.PTRACE_SETSIGMASK, tid, &set); err != nil {
		return fmt.Errorf("forksnap: set the signal mask of %d: %w", tid, err)
	}
	return nil
}

func ptraceSignalMask(req, tid int, set *signalSet) error {
	_, _, e := unix.Syscall6(unix.SYS_PTRACE, uintptr(req), uintptr(tid), unsafe.Sizeof(*set), uintptr(unsafe.Pointer(set)), 0, 0)
	if e != 0 {
		return e
	}
	return nil
}

// seize は PTRACE_SEIZE で付く（unix.PtraceSeize は設定を渡せない）。
func seize(tid, opts int) error {
	_, _, e := unix.Syscall6(unix.SYS_PTRACE, unix.PTRACE_SEIZE, uintptr(tid), 0, uintptr(opts), 0, 0)
	if e != 0 {
		return e
	}
	return nil
}
