package delve

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// dumpPoll は、コアダンプの進み具合を dlv に聞くたびに待つ長さ（ミリ秒）。
const dumpPoll = 200

// HoldForDump は、対象を止めたままにし、コアダンプを取る関数 dump と、元に戻す関数 release を返す（agent.DumpHolder を満たす）。
// ptrace は1つのプロセスに1つなので、付けているあいだは gcore で取れない。代わりに、付けている dlv に取らせる。
//
// 動いている対象は、release で動き出す。ブレークポイントで止まっている対象は、止まったまま残る。どちらも、止まった通知
// （Stopped）は出さない。release を呼ぶまで、ほかの操作（Continue、Detach など）は待つ。release は何度呼んでもよい。
func (s *debugSession) HoldForDump(ctx context.Context) (dump func(ctx context.Context, core string) error, release func(), err error) {
	s.mu.Lock()
	var (
		held     = make(chan struct{})
		released = make(chan struct{})
		once     sync.Once
	)
	release = func() {
		once.Do(func() {
			close(released)
			s.mu.Unlock()
		})
	}
	err = s.await(ctx, held, func() error {
		close(held)
		<-released
		return nil
	})
	if err != nil {
		release()
		return nil, nil, err
	}
	return s.dumpCore, release, nil
}

// dumpCore は、止まっている対象のコアダンプを、所有者だけが読めるファイル core に書く。HoldForDump のあいだに呼ぶ。
func (s *debugSession) dumpCore(ctx context.Context, core string) error {
	// ダンプにはプロセスのメモリの中身が入る。dlv は、ファイルがあれば権限を変えずに書くので、先に作っておく。
	f, err := os.OpenFile(core, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("delve: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("delve: %w", err)
	}
	st, err := s.srv.client.CoreDumpStart(core)
	if err != nil {
		if noDump(err) {
			return fmt.Errorf("delve: dump process %d: %w: %w", s.process.PID, domain.ErrDebuggerAttached, err)
		}
		return fmt.Errorf("delve: dump process %d: %w", s.process.PID, err)
	}
	for st.Dumping {
		if ctx.Err() != nil {
			// 取り消しても、書くのをやめるまで Dumping のまま。
			_ = s.srv.client.CoreDumpCancel()
		}
		st = s.srv.client.CoreDumpWait(dumpPoll)
	}
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case st.Err != "":
		return fmt.Errorf("delve: dump process %d: %w", s.process.PID, errors.New(st.Err))
	case !st.AllDone: // 接続が切れると、空の答えになる
		return fmt.Errorf("delve: dump process %d: dlv stopped before the dump was complete", s.process.PID)
	}
	return nil
}

// noDump は、dlv がコアダンプを取れないというエラーか。v1.6.1 より前の dlv には、その操作（DumpStart）がない
// （https://github.com/go-delve/delve/blob/v1.7.3/CHANGELOG.md の 1.6.1）。
func noDump(err error) bool {
	return strings.Contains(err.Error(), "can't find method") || strings.Contains(err.Error(), "unknown method") ||
		strings.Contains(err.Error(), "core dumping not supported")
}
