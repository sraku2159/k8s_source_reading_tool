package forksnap

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
)

// RunHelper はヘルパーの本体（`kaidoku-dev forksnap -pid N -binary PATH`）。args はサブコマンドの名前を除いた
// 引数。プロセス pid にアタッチし、stdin から要求を読み、stdout に通知を書く（形は wire.go）。エージェントが
// close を送るか stdin を閉じると、int3 を戻して nil を返す。対象が終わったときも、当たりを書き終えて nil を返す。
//
// int3 を書く前に patches を送り、エージェントの ack を待つ。ヘルパーが思いがけず終わっても、エージェントは
// 受け取った patches で Restore して元に戻せる。子プロセスを作ったときも、ptrace を外す前に forked を送るので、
// エージェントは、hit が届かなかった子プロセスを捨てられる。
func RunHelper(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("forksnap", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	pid := fs.Int("pid", 0, "the process to attach to")
	binary := fs.String("binary", "", "the executable of the process")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("forksnap: %w", err)
	}
	if *pid <= 0 || *binary == "" {
		return fmt.Errorf("forksnap: -pid and -binary are required")
	}
	h := &helperLoop{out: &eventWriter{w: stdout}, acks: make(chan int64, 1), sets: make(chan setRequest),
		closing: make(chan struct{}), done: make(chan struct{})}
	go h.read(stdin)
	defer close(h.done)
	return h.run(ctx, *pid, *binary)
}

// helperLoop はヘルパーの状態。read が stdin を読み、run が要求を1つずつ処理する。
type helperLoop struct {
	out     *eventWriter
	acks    chan int64
	sets    chan setRequest
	closing chan struct{} // close を受け取るか stdin が閉じたら閉じる
	done    chan struct{} // run が返ったら閉じる
	current atomic.Int64  // 処理中の set の id（BeforePatch が patches に添える）
}

func (h *helperLoop) run(ctx context.Context, pid int, binary string) error {
	s, err := Start(ctx, pid, binary, Options{BeforePatch: h.beforePatch, OnFork: h.onFork})
	if err != nil {
		h.out.write(helperEvent{Fatal: toWireError(err)})
		return err
	}
	forwarded := make(chan struct{})
	go func() {
		defer close(forwarded)
		for hit := range s.Hits() {
			h.out.write(helperEvent{Hit: toWireHit(hit)})
		}
	}()
	h.out.write(helperEvent{Ready: &struct{}{}})
	for {
		select {
		case r := <-h.sets:
			h.current.Store(r.ID)
			err := s.SetFunctions(ctx, fromWireTargets(r.Targets))
			h.out.write(helperEvent{Result: &resultEvent{ID: r.ID, Error: toWireError(err)}})
		case <-h.closing:
			err := s.Close(context.WithoutCancel(ctx))
			<-forwarded
			return err
		case <-s.Done():
			<-forwarded
			if err := s.Err(); !errors.Is(err, errTargetExited) {
				return err
			}
			return nil
		case <-ctx.Done():
			err := s.Close(context.WithoutCancel(ctx))
			<-forwarded
			return errors.Join(ctx.Err(), err)
		}
	}
}

// beforePatch は、書く箇所をエージェントに送り、ack を待つ。待つあいだに close が来たら書かない。
func (h *helperLoop) beforePatch(patches []Patch) error {
	id := h.current.Load()
	h.out.write(helperEvent{Patches: &patchesEvent{ID: id, Patches: toWirePatches(patches)}})
	for {
		select {
		case got := <-h.acks:
			if got == id {
				return nil
			}
		case <-h.closing:
			return fmt.Errorf("forksnap: closing before the agent acknowledged the patches: %w", ErrClosed)
		}
	}
}

// onFork は、作った子プロセスをエージェントに知らせる。
func (h *helperLoop) onFork(hit Hit) { h.out.write(helperEvent{Forked: toWireHit(hit)}) }

// read は stdin の要求を振り分ける。stdin が閉じるか読めなくなったら closing を閉じる。
func (h *helperLoop) read(stdin io.Reader) {
	defer close(h.closing)
	sc := bufio.NewScanner(stdin)
	for sc.Scan() {
		var r helperRequest
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			return
		}
		switch {
		case r.Set != nil:
			select {
			case h.sets <- *r.Set:
			case <-h.done:
				return
			}
		case r.Ack != nil:
			select {
			case h.acks <- r.Ack.ID:
			case <-h.done:
				return
			}
		case r.Close != nil:
			return
		}
	}
}

// eventWriter は通知を1行ずつ書く。当たりの goroutine と要求の処理から同時に書くので、行が混ざらないよう
// 1行ずつ書く。書けなくなったら（エージェントが読むのをやめたら）それからは捨てる。
type eventWriter struct {
	mu  sync.Mutex
	w   io.Writer
	err error
}

func (e *eventWriter) write(ev helperEvent) {
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.err != nil {
		return
	}
	_, e.err = e.w.Write(append(b, '\n'))
}
