package usecase

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// leftDetachLimit は、前の記録で外せなかったアタッチを外し直すのを待つ上限。待つあいだ、次の記録は始まらない。
const leftDetachLimit = 5 * time.Second

// detacher は、外せるアタッチ（port.TraceSession と port.NetSession）。もう外れていれば、Detach は何もせずに nil を返す。
type detacher interface {
	Detach(ctx context.Context) error
}

// leftAttachments は、記録を終えるときに外せなかったアタッチ。忘れると、バックエンドを起動し直すまで対象に uprobe が残り、対象が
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

// detach は、合わせて leftDetachLimit を上限に、すべてを外し直す。外せなかったものは残し、エラーをまとめて返す。
func (l *leftAttachments) detach(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, leftDetachLimit)
	defer cancel()
	var left []detacher
	var errs []error
	for _, d := range l.list {
		if err := d.Detach(ctx); err != nil {
			left = append(left, d)
			errs = append(errs, fmt.Errorf("detach what the last recording left attached: %w", err))
		}
	}
	l.list = left
	return errors.Join(errs...)
}
