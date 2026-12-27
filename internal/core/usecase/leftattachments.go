package usecase

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// leftDetachLimit は、前の記録で外せなかったアタッチを外し直すのを待つ上限。待つあいだ、次の記録は始まらない。
const leftDetachLimit = 5 * time.Second

// detacher は、外せるアタッチ（port.TraceSession、port.NetSession、captureDetacher）。もう外れていれば、Detach は何もせずに nil を返す。
type detacher interface {
	Detach(ctx context.Context) error
}

// leftAttachments は、記録を終えるとき（始めるのに失敗したときを含む）に外せなかったアタッチ。忘れると、バックエンドを起動し直すまで対象に uprobe が残り、対象が
// 遅くなる。ゼロ値で使える。
type leftAttachments struct {
	mu   sync.Mutex
	list []detacher
}

func (l *leftAttachments) add(d detacher) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.list = append(l.list, d)
}

// detach は、すべてを同時に外し直し、leftDetachLimit を上限に待つ。同時に外すのは、応えないエージェントが1つあっても、ほかを外すため。
// 外せなかったものは残し、エラーをまとめて返す。
func (l *leftAttachments) detach(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, leftDetachLimit)
	defer cancel()
	failed := make([]error, len(l.list))
	var wg sync.WaitGroup
	for i, d := range l.list {
		wg.Go(func() { failed[i] = d.Detach(ctx) })
	}
	wg.Wait()
	var left []detacher
	var errs []error
	for i, d := range l.list {
		if failed[i] != nil {
			left = append(left, d)
			errs = append(errs, fmt.Errorf("detach what the last recording left attached: %w", failed[i]))
		}
	}
	l.list = left
	return errors.Join(errs...)
}

// detachAfter は、cause で使わなくなったアタッチ d を外す。外すのにも失敗したら d を残し、そのエラーを cause に足して返す。ctx が
// 取り消されていても外す。
func (l *leftAttachments) detachAfter(ctx context.Context, d detacher, cause error) error {
	if err := d.Detach(context.WithoutCancel(ctx)); err != nil {
		l.add(d)
		return fmt.Errorf("%w (and detach: %w)", cause, err)
	}
	return cause
}

// captureDetacher は、スナップショットのアタッチを detacher にする。残ると、エージェントは同じプロセスへの次のアタッチを断り、
// スナップショットを1つも取れない。
type captureDetacher struct{ port.CaptureSession }

func (d captureDetacher) Detach(ctx context.Context) error { return d.Close(ctx) }
