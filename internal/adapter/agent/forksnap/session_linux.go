//go:build linux && (amd64 || arm64)

package forksnap

import (
	"context"
	"debug/elf"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// cloneFlags は写しを作る clone の引数。CLONE_PARENT で写しの親を対象の親にし（対象の子のゾンビにしない）、
// 終わったときに親へ SIGCHLD を送る（ptrace には PTRACE_EVENT_FORK として届く）。
const cloneFlags = unix.CLONE_PARENT | uint64(unix.SIGCHLD)

// pollInterval は、SIGCHLD を取りこぼしたときのための見回りの間隔。
const pollInterval = 20 * time.Millisecond

// Session は、1つのプロセスに付けた ptrace。作るのは Start。
type Session struct {
	reqs   chan request
	done   chan struct{}
	err    error // done が閉じたあとに読む
	hits   *queue
	closed sync.Once
}

type request struct {
	run   func(*tracer) error
	close bool
	reply chan error
}

// Start は、プロセス pid のすべてのスレッドに ptrace を付ける。binary はそのプロセスのバイナリ（番地を引く）。
// 写す関数は SetFunctions で置く。使い終わったら Close する（int3 を残したまま終わると、対象は SIGTRAP で落ちる）。
func Start(ctx context.Context, pid int, binary string, opts Options) (*Session, error) {
	syms, err := openSymbols(binary)
	if err != nil {
		return nil, err
	}
	bias, err := biasOf(pid, binary)
	if err != nil {
		syms.close()
		return nil, err
	}
	s := &Session{reqs: make(chan request), done: make(chan struct{}), hits: newQueue()}
	started := make(chan error, 1)
	go func() {
		// ptrace の要求は、取り付けたスレッドからしか出せない。
		runtime.LockOSThread()
		defer syms.close()
		t := &tracer{pid: pid, syms: syms, bias: bias, opts: opts, hits: s.hits,
			threads: map[int]bool{}, bps: map[uint64]*breakpoint{}, placed: map[uint64]bool{},
			limits: map[string]int{}, made: map[string]int{}}
		s.err = t.run(started, s.reqs)
		s.hits.close()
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
		// 取り付けの途中で抜けても、取り付けが終わったら外す。
		go func() {
			if <-started == nil {
				s.Close(context.Background())
			}
		}()
		return nil, ctx.Err()
	}
}

// SetFunctions は、写しを作る関数を targets に置き換える（入れ替えのあいだ止まるのは1スレッドだけ）。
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
		t.limits = limits
		return t.withStopped(func(tid int) error { return t.setBreakpoints(tid, t.armable(addrs)) })
	}})
}

// Hits は、当たるたびに1つ届く。Close するか対象が終わると閉じる。写しを捨てるのは受け取った側なので、閉じるまで
// 読み続けること。
func (s *Session) Hits() <-chan Hit { return s.hits.out }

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

// Close は、int3 をすべて元の命令に戻し、すべてのスレッドから外れる。作った写しは残す。対象がもう終わっていたとき、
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

func biasOf(pid int, binary string) (uint64, error) {
	f, err := elf.Open(binary)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	if f.Type != elf.ET_DYN {
		return 0, nil
	}
	maps, err := os.ReadFile(fmt.Sprintf("/proc/%d/maps", pid))
	if err != nil {
		return 0, err
	}
	exe, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
	if err != nil {
		return 0, err
	}
	return loadBias(f, string(maps), exe)
}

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
	hits *queue

	threads map[int]bool
	bps     map[uint64]*breakpoint // 実行中の番地から
	placed  map[uint64]bool        // 一度でも int3 を置いた番地（外したあとに届いた当たりを見分ける）
	pending map[int]syscall.Signal // 1命令進めるあいだに届いた、あとで渡すシグナル
	limits  map[string]int         // 関数ごとの写しの上限（SetFunctions で置き換える）
	made    map[string]int         // 関数ごとに作った写しの数（Session のあいだ続けて数える）
}

// exhausted は、関数 fn の写しが上限に達したかを返す。
func (t *tracer) exhausted(fn string) bool { return t.made[fn] >= t.limits[fn] }

// armable は、addrs（リンクしたときの番地から関数の名前）のうち、上限に達していない関数の番地を返す。
func (t *tracer) armable(addrs map[uint64]string) map[uint64]string {
	out := make(map[uint64]string, len(addrs))
	for addr, fn := range addrs {
		if !t.exhausted(fn) {
			out[addr] = fn
		}
	}
	return out
}

var errTargetExited = errors.New("forksnap: target exited")

func (t *tracer) run(started chan<- error, reqs <-chan request) error {
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGCHLD)
	defer signal.Stop(sigs)
	t.pending = map[int]syscall.Signal{}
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
			r.reply <- r.run(t)
		case <-sigs:
		case <-tick.C:
		}
		if err := t.drain(); err != nil {
			return err
		}
	}
}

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
			opts := unix.PTRACE_O_TRACECLONE | unix.PTRACE_O_TRACEFORK | unix.PTRACE_O_TRACEVFORK | unix.PTRACE_O_TRACEEXEC
			if err := seize(tid, opts); err != nil {
				if errors.Is(err, unix.ESRCH) {
					continue // 読んだあとに終わったスレッド
				}
				return fmt.Errorf("forksnap: seize %d: %w", tid, err)
			}
			t.threads[tid] = true
			added++
		}
		if added == 0 {
			return nil
		}
	}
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

// handle は、スレッド tid の停止 st を1つ処理し、多くの場合は続けさせる。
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
		// 対象が自分で作った子。int3 を写された子を外す前に元に戻す。
		if msg, err := unix.PtraceGetEventMsg(tid); err == nil {
			t.releaseForeign(int(msg))
		}
	case unix.PTRACE_EVENT_EXEC:
		return fmt.Errorf("forksnap: target executed a new program")
	case unix.PTRACE_EVENT_STOP:
		// PTRACE_INTERRUPT の停止、新しいスレッドの最初の停止、グループの停止。続けさせる（ジョブ制御の停止は止めない）。
	case 0:
		sig := st.StopSignal()
		if sig == syscall.SIGTRAP {
			return t.trap(tid)
		}
		if sig != syscall.SIGSTOP {
			return t.cont(tid, sig)
		}
	}
	return t.cont(tid, 0)
}

func (t *tracer) cont(tid int, sig syscall.Signal) error {
	if p, ok := t.pending[tid]; ok && sig == 0 {
		sig = p
	}
	delete(t.pending, tid)
	if err := unix.PtraceCont(tid, int(sig)); err != nil && !errors.Is(err, unix.ESRCH) {
		return fmt.Errorf("forksnap: cont %d: %w", tid, err)
	}
	return nil
}

// trap は SIGTRAP の停止を処理する。置いている int3 なら写す。外した int3 に外す前に当たっていたなら、
// プログラムカウンタを戻して元の命令からやり直させる。
func (t *tracer) trap(tid int) error {
	var r unix.PtraceRegs
	if err := unix.PtraceGetRegs(tid, &r); err != nil {
		return t.cont(tid, 0)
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
	return t.cont(tid, 0)
}

// hit は、スレッド tid が addr の int3 に当たったときに写しを作り、元の命令を1つ進めて int3 を置き直す。
func (t *tracer) hit(tid int, regs unix.PtraceRegs, addr uint64, bp *breakpoint) error {
	start := time.Now()
	saved := regs
	setPC(&saved, addr)
	h := Hit{Function: bp.function, TID: tid, At: start, Goroutine: t.goroutine(tid, gPointer(&saved))}
	if !t.exhausted(bp.function) {
		h.Child, h.Err = t.inject(tid, saved)
		if h.Child != 0 {
			t.made[bp.function]++
		}
	}
	if err := t.resume(tid, saved, addr, bp); err != nil {
		return err
	}
	h.Paused = time.Since(start)
	t.hits.push(h)
	return nil
}

// resume は、当たったスレッドを当たった瞬間のレジスタに戻し、元の命令を1つ進めてから int3 を置き直して続けさせる。
// 1命令進めるあいだ int3 は外れているので、ほかのスレッドがその番地を通っても当たらない。
func (t *tracer) resume(tid int, saved unix.PtraceRegs, addr uint64, bp *breakpoint) error {
	if err := unix.PtraceSetRegs(tid, &saved); err != nil {
		return fmt.Errorf("forksnap: restore registers of %d: %w", tid, err)
	}
	if err := poke(tid, addr, bp.orig); err != nil {
		return err
	}
	if _, err := t.step(tid); err != nil {
		return err
	}
	if t.exhausted(bp.function) {
		// 上限に達した。この関数の int3 をすべて外し、それからは止めない（ほかの本体の分も、このスレッドで書く）。
		delete(t.bps, addr)
		if err := t.removeFunction(tid, bp.function); err != nil {
			return err
		}
	} else if _, still := t.bps[addr]; still {
		if err := poke(tid, addr, breakInsn); err != nil {
			return err
		}
	}
	return t.cont(tid, 0)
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

// inject は、止まっているスレッド tid に clone を実行させて写しを作り、写しを当たった瞬間のレジスタと命令に戻して、
// 止めたまま外す。
func (t *tracer) inject(tid int, saved unix.PtraceRegs) (int, error) {
	r := saved
	setupClone(&r, t.syms.syscall+t.bias, cloneFlags)
	if err := unix.PtraceSetRegs(tid, &r); err != nil {
		return 0, fmt.Errorf("forksnap: set registers: %w", err)
	}
	st, err := t.step(tid)
	if err != nil {
		return 0, err
	}
	if event(st) != unix.PTRACE_EVENT_FORK {
		// clone が失敗した（メモリ不足など）。戻り値は負の errno。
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
	child := int(msg)
	if _, err := t.step(tid); err != nil { // syscall を終わらせる
		return child, err
	}
	return child, t.prepareChild(child, saved)
}

// prepareChild は、写しの最初の停止を待ち、レジスタを当たった瞬間に戻し、写された int3 をすべて元の命令に戻して、
// 止めたまま外す。
func (t *tracer) prepareChild(child int, saved unix.PtraceRegs) error {
	if err := waitStopped(child); err != nil {
		return err
	}
	if err := unix.PtraceSetRegs(child, &saved); err != nil {
		return fmt.Errorf("forksnap: child registers: %w", err)
	}
	if err := t.restoreAll(child); err != nil {
		return err
	}
	return detachStopped(child)
}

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
			return st, fmt.Errorf("forksnap: thread %d exited while stepping", tid)
		case !st.Stopped():
		case event(st) != 0, st.StopSignal() == syscall.SIGTRAP:
			return st, nil
		default:
			t.pending[tid] = st.StopSignal()
		}
	}
}

// withStopped は、対象のスレッドを1つ止めて f を呼び、続けさせる（メモリを書き換えるには、止まったスレッドが要る）。
// 止めるのを待つあいだに届いたほかの停止は、ふだんどおり処理する。
func (t *tracer) withStopped(f func(tid int) error) error {
	for tid := range t.threads {
		if err := t.interrupt(tid); err != nil {
			continue // 終わったスレッド
		}
		ferr := f(tid)
		if err := t.cont(tid, 0); err != nil {
			return err
		}
		return ferr
	}
	return errTargetExited
}

// interrupt はスレッドを PTRACE_INTERRUPT で止め、その停止まで待つ。
func (t *tracer) interrupt(tid int) error {
	if err := unix.PtraceInterrupt(tid); err != nil {
		return err
	}
	for {
		var st unix.WaitStatus
		if _, err := wait4(tid, &st, unix.WALL); err != nil {
			delete(t.threads, tid)
			return err
		}
		if st.Stopped() && event(st) == unix.PTRACE_EVENT_STOP {
			return nil
		}
		if err := t.handle(tid, st); err != nil {
			return err
		}
		if !t.threads[tid] {
			return fmt.Errorf("forksnap: thread %d exited", tid)
		}
	}
}

// setBreakpoints は、置いている int3 を want に合わせる（止まっているスレッド tid でメモリを書く）。
// want はリンクしたときの番地から関数の名前。
func (t *tracer) setBreakpoints(tid int, want map[uint64]string) error {
	runAddr := map[uint64]string{}
	for addr, name := range want {
		runAddr[addr+t.bias] = name
	}
	for addr, bp := range t.bps {
		if _, keep := runAddr[addr]; keep {
			continue
		}
		if err := poke(tid, addr, bp.orig); err != nil {
			return err
		}
		delete(t.bps, addr)
	}
	var patches []Patch
	for addr, name := range runAddr {
		if bp, ok := t.bps[addr]; ok {
			bp.function = name
			continue
		}
		orig := make([]byte, len(breakInsn))
		if _, err := unix.PtracePeekData(tid, uintptr(addr), orig); err != nil {
			return fmt.Errorf("forksnap: read %#x: %w", addr, err)
		}
		patches = append(patches, Patch{Addr: addr, Orig: orig})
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

// detachAll は、すべてのスレッドを止めてから外す。外す前に、外した int3 に当たっていたスレッドは元の命令に戻す。
func (t *tracer) detachAll() {
	for tid := range t.threads {
		if t.interrupt(tid) != nil {
			continue
		}
		// 外す前に int3 に当たっていたスレッドの SIGTRAP は、interrupt が PTRACE_INTERRUPT の停止より先に受け取り、
		// trap がプログラムカウンタを戻してある。
		_ = unix.PtraceDetach(tid)
	}
	t.threads = map[int]bool{}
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

// seize は PTRACE_SEIZE で付く（unix.PtraceSeize は設定を渡せない）。
func seize(tid, opts int) error {
	_, _, e := unix.Syscall6(unix.SYS_PTRACE, unix.PTRACE_SEIZE, uintptr(tid), 0, uintptr(opts), 0, 0)
	if e != 0 {
		return e
	}
	return nil
}
