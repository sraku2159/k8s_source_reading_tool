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

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/binfo"
)

// RunHelper はヘルパーの本体（`kaidoku-dev forksnap [-definitions DIR] -pid N -binary PATH`）。args はサブコマンドの名前を
// 除いた引数。binaries は、外の定義の置き場 DIR（-definitions がなければ空）から、バイナリの読み方を返す関数を作る。
// プロセス pid に取り付け、stdin から要求を読み、stdout に知らせを書く（形は wire.go）。エージェントが
// close を送るか stdin を閉じると、int3 を戻して nil を返す。対象が終わったときも、当たりを書き終えて nil を返す。
//
// int3 を書く前に patches を送り、エージェントの ack を待つ。ヘルパーが思いがけず終わっても、エージェントは
// 受け取った patches で Restore して元に戻せる。
func RunHelper(ctx context.Context, args []string, binaries func(dir string) (binfo.Opener, error), stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("forksnap", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	pid := fs.Int("pid", 0, "the process to attach to")
	binary := fs.String("binary", "", "the executable of the process")
	definitions := fs.String("definitions", "", "the directory of the external definitions")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("forksnap: %w", err)
	}
	if *pid <= 0 || *binary == "" {
		return fmt.Errorf("forksnap: -pid and -binary are required")
	}
	opener, err := binaries(*definitions)
	if err != nil {
		return fmt.Errorf("forksnap: %w", err)
	}
	h := &helperLoop{binaries: opener, out: &eventWriter{w: stdout}, acks: make(chan int64, 1), sets: make(chan setRequest),
		closing: make(chan struct{}), done: make(chan struct{})}
	go h.read(stdin)
	defer close(h.done)
	return h.run(ctx, *pid, *binary)
}

// helperLoop はヘルパーの状態。read が stdin を読み、run が要求を1つずつ処理する。
type helperLoop struct {
	binaries binfo.Opener
	out      *eventWriter
	acks     chan int64
	sets     chan setRequest
	closing  chan struct{} // close を受け取るか stdin が閉じたら閉じる
	done     chan struct{} // run が返ったら閉じる
	current  atomic.Int64  // 処理中の set の id（BeforePatch が patches に添える）
}

func (h *helperLoop) run(ctx context.Context, pid int, binary string) error {
	s, err := Start(ctx, pid, binary, Options{BeforePatch: h.beforePatch, Binaries: h.binaries})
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

// eventWriter は知らせを1行ずつ書く。当たりの goroutine と要求の処理から同時に書くので、行が混ざらないよう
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
