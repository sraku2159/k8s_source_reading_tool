package forksnap

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/internal/queue"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Helper は、ヘルパー（RunHelper）を別のプロセスとして起動し、スナップショットを作らせる（エージェントの側）。ptrace を
// ヘルパーのプロセスに閉じ込めるので、エージェントのほかの goroutine やスレッドは ptrace の決まりに縛られない。
//
// スナップショット（Hit.Child）は clone(CLONE_PARENT) で作るので、親は対象の親（エージェント）になる。ヘルパーは子プロセスを
// SIGSTOP で止めたまま ptrace から外して知らせる。捨てる（kill して wait4 する）のはエージェント。
//
// ヘルパーは対象の祖先ではない（どちらもエージェントの子）ので、Yama の ptrace_scope が 1 のカーネルでは、
// ヘルパーに CAP_SYS_PTRACE が要る（フェーズ1のコンポーネントの Box は持っている。Delve と同じ）。
type Helper struct {
	// Path はヘルパーの実行ファイル。Args はその引数の先頭（例: kaidoku-dev なら {"forksnap"}）で、Helper が
	// -pid と -binary を足す。
	Path string
	Args []string
	// Env はヘルパーの環境変数。nil ならエージェントの環境を引き継ぐ。
	Env []string
	// Stderr はヘルパーの標準エラー。nil なら捨てる。
	Stderr io.Writer
}

// NewHelper は、いま動いている実行ファイルの forksnap サブコマンドをヘルパーにする Helper を返す。
func NewHelper() (*Helper, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("forksnap: %w", err)
	}
	return &Helper{Path: exe, Args: []string{"forksnap"}}, nil
}

// Fork はヘルパーを起動して p にアタッチさせ、アタッチしたら返す。p がなければ domain.ErrNotFound を包んで返す。
func (h *Helper) Fork(ctx context.Context, p domain.Process) (*HelperSession, error) {
	args := append(append([]string{}, h.Args...), "-pid", strconv.Itoa(p.PID), "-binary", p.BinaryPath)
	cmd := exec.Command(h.Path, args...)
	cmd.Env, cmd.Stderr = h.Env, h.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("forksnap: %w", err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("forksnap: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("forksnap: start the helper: %w", err)
	}
	s := &HelperSession{pid: p.PID, cmd: cmd, in: in, hits: queue.New[Hit](), results: map[int64]chan error{},
		forked: map[int]Hit{}, ready: make(chan error, 1), done: make(chan struct{})}
	go s.read(out)
	select {
	case err := <-s.ready:
		if err != nil {
			<-s.done
			return nil, fmt.Errorf("forksnap: attach to %s (PID %d): %w", p.Component, p.PID, err)
		}
		return s, nil
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		<-s.done
		return nil, ctx.Err()
	}
}

// HelperSession は、ヘルパーを通した1つのプロセスへのアタッチ。forkcapture.ForkSession を満たす。
type HelperSession struct {
	pid  int
	cmd  *exec.Cmd
	hits *queue.Queue[Hit]

	writeMu sync.Mutex // 要求の行が混ざらないよう
	in      io.WriteCloser
	setMu   sync.Mutex // set は1つずつ（ヘルパーは patches の ack を待つあいだ、次の set を読まない）

	mu       sync.Mutex
	nextID   int64
	results  map[int64]chan error
	patches  []Patch     // ヘルパーに書かせた箇所（ヘルパーが思いがけず終わったら、これで元に戻す）
	forked   map[int]Hit // 作ったと知らされ、当たりがまだ届いていない子プロセス（pid から。finish が受け取る側に渡す）
	closing  bool
	ready    chan error
	readyErr bool

	done chan struct{}
	err  error
}

// SetFunctions は Session.SetFunctions と同じ決まりで、スナップショットを取る関数を置き換える。プロセスにない関数があれば
// domain.ErrNotFound を、上限が 1 未満なら domain.ErrInvalidArgument を包んで返し、前のまま続ける。
func (s *HelperSession) SetFunctions(ctx context.Context, targets []Target) error {
	if _, err := validTargets(targets); err != nil {
		return err
	}
	s.setMu.Lock()
	defer s.setMu.Unlock()
	s.mu.Lock()
	s.nextID++
	id, reply := s.nextID, make(chan error, 1)
	s.results[id] = reply
	s.mu.Unlock()
	if err := s.send(helperRequest{Set: &setRequest{ID: id, Targets: toWireTargets(targets)}}); err != nil {
		return err
	}
	select {
	case err := <-reply:
		return err
	case <-s.done:
		return fmt.Errorf("forksnap: helper ended: %w", ErrClosed)
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Hits は、当たるたびに1つ届く。ヘルパーが終わると閉じる。
func (s *HelperSession) Hits() <-chan Hit { return s.hits.Out() }

// Done は、ヘルパーが終わると閉じる。
func (s *HelperSession) Done() <-chan struct{} { return s.done }

// Err は、Close で頼まないのにヘルパーが終わった理由を返す。対象が終わったので終わったときは ErrClosed だけを包む。ほかのエラーは、
// ヘルパーが思いがけず終わったこと。Close で終わったときと、まだ動いているときは nil。Hits が閉じたあとは、終わった理由が決まっている。
func (s *HelperSession) Err() error {
	select {
	case <-s.done:
		return s.err
	default:
		return nil
	}
}

// Close は、ヘルパーに int3 を戻させて終わらせる。ctx が先に終わったら、ヘルパーを kill して、エージェントが
// 自分で int3 を戻す。
func (s *HelperSession) Close(ctx context.Context) error {
	s.mu.Lock()
	s.closing = true
	s.mu.Unlock()
	if err := s.send(helperRequest{Close: &struct{}{}}); err != nil {
		<-s.done
		return s.Err()
	}
	select {
	case <-s.done:
		return s.Err()
	case <-ctx.Done():
		_ = s.cmd.Process.Kill()
		<-s.done
		return ctx.Err()
	}
}

func (s *HelperSession) send(r helperRequest) error {
	b, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("forksnap: %w", err)
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, err := s.in.Write(append(b, '\n')); err != nil {
		return fmt.Errorf("forksnap: write to the helper: %w", ErrClosed)
	}
	return nil
}

// read はヘルパーの通知を読む。読み終わったら（ヘルパーが終わったら）後始末をして done を閉じる。
func (s *HelperSession) read(out io.Reader) {
	sc := bufio.NewScanner(out)
	var readErr error
	for sc.Scan() {
		var ev helperEvent
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			readErr = fmt.Errorf("forksnap: helper wrote %q: %w", sc.Text(), err)
			_ = s.cmd.Process.Kill()
			break
		}
		if err := s.handle(ev); err != nil {
			readErr = err
			_ = s.cmd.Process.Kill()
			break
		}
	}
	s.finish(readErr)
}

func (s *HelperSession) handle(ev helperEvent) error {
	switch {
	case ev.Ready != nil:
		s.signalReady(nil)
	case ev.Fatal != nil:
		s.signalReady(fromWireError(ev.Fatal))
	case ev.Patches != nil:
		patches, err := fromWirePatches(ev.Patches.Patches)
		if err != nil {
			return err
		}
		s.mu.Lock()
		s.patches = append(s.patches, patches...)
		s.mu.Unlock()
		return s.send(helperRequest{Ack: &ackRequest{ID: ev.Patches.ID}})
	case ev.Result != nil:
		s.mu.Lock()
		reply, ok := s.results[ev.Result.ID]
		delete(s.results, ev.Result.ID)
		s.mu.Unlock()
		if ok {
			reply <- fromWireError(ev.Result.Error)
		}
	case ev.Forked != nil:
		s.mu.Lock()
		s.forked[ev.Forked.Child] = fromWireHit(ev.Forked)
		s.mu.Unlock()
	case ev.Hit != nil:
		s.mu.Lock()
		delete(s.forked, ev.Hit.Child)
		s.mu.Unlock()
		s.hits.Push(fromWireHit(ev.Hit))
	}
	return nil
}

func (s *HelperSession) signalReady(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.readyErr {
		s.readyErr = true
		s.ready <- err
	}
}

// finish はヘルパーの終わりを待ち、Close で頼んで終わったのでなければ、書かせた箇所を元に戻す。当たりが届かなかった子プロセスは、
// 受け取る側が捨てられるよう、エラーを添えた当たりにして渡す。
func (s *HelperSession) finish(readErr error) {
	_ = s.in.Close()
	waitErr := s.cmd.Wait()
	s.mu.Lock()
	closing, patches, forked := s.closing, s.patches, s.forked
	s.mu.Unlock()
	for _, h := range forked {
		h.Err = fmt.Errorf("forksnap: helper ended before the snapshot was ready: %w", ErrClosed)
		s.hits.Push(h)
	}
	s.signalReady(fmt.Errorf("helper ended before attaching: %w", errors.Join(readErr, waitErr)))
	var err error
	if !closing || readErr != nil || waitErr != nil {
		err = errors.Join(readErr, waitErr)
		if rerr := Restore(s.pid, patches); rerr != nil && !errors.Is(rerr, os.ErrNotExist) && !errors.Is(rerr, syscall.ESRCH) {
			err = errors.Join(err, fmt.Errorf("forksnap: restore after the helper ended: %w", rerr))
		}
		if err == nil {
			err = fmt.Errorf("forksnap: helper ended: %w", ErrClosed)
		}
	}
	s.err = err
	close(s.done) // 当たりを読み終えた側が Err で理由を読めるよう、hits より先に閉じる。
	s.hits.Close()
}
