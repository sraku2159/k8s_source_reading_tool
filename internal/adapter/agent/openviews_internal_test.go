package agent

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// closeCounter は、閉じた回数だけを数える port.SnapshotView。
type closeCounter struct {
	port.SnapshotView
	closed atomic.Int32
	err    error
}

func (c *closeCounter) Close(context.Context) error {
	c.closed.Add(1)
	return c.err
}

// 開いたあとに読む操作が来なければ、idle が過ぎたところで閉じる（バックエンドが閉じずにいなくなったとき、#975）。
// 読む操作が来るたびに、時間を初めから測り直す。使っているあいだは閉じない。
func TestOpenViewsCloseUnusedViews(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		o := newOpenViews(time.Minute, nil)
		v := &closeCounter{}
		id := o.add(v)
		read := func(d time.Duration) error {
			return o.use(id, func(port.SnapshotView) error { time.Sleep(d); return nil })
		}
		time.Sleep(50 * time.Second)
		if err := read(5 * time.Minute); err != nil || v.closed.Load() != 0 {
			t.Fatalf("read for longer than idle = %v, closed %d times; want the view kept open", err, v.closed.Load())
		}
		time.Sleep(50 * time.Second)
		if err := read(0); err != nil {
			t.Fatalf("read before idle = %v, want the view open", err)
		}
		time.Sleep(59 * time.Second)
		synctest.Wait()
		if v.closed.Load() != 0 {
			t.Fatal("closed before idle passed since the last read")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if v.closed.Load() != 1 {
			t.Fatalf("closed %d times after idle, want once", v.closed.Load())
		}
		if err := read(0); !errors.Is(err, domain.ErrNotReady) {
			t.Errorf("read after idle = %v, want ErrNotReady so that the caller opens it again", err)
		}
		if err := o.close(t.Context(), id); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("close after idle = %v, want ErrNotFound", err)
		}
	})
}

// 閉じたものは1回だけ閉じる。使っている途中で閉じても、時間がたったときに閉じ直さない。
func TestOpenViewsCloseOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		o := newOpenViews(time.Minute, nil)
		used, rest := &closeCounter{}, &closeCounter{}
		id := o.add(used)
		o.add(rest)
		if err := o.use(id, func(port.SnapshotView) error { return o.close(t.Context(), id) }); err != nil {
			t.Fatalf("close while in use = %v", err)
		}
		if err := o.closeAll(t.Context()); err != nil {
			t.Fatalf("closeAll = %v", err)
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		if used.closed.Load() != 1 || rest.closed.Load() != 1 {
			t.Errorf("closed %d and %d times, want once each", used.closed.Load(), rest.closed.Load())
		}
	})
}

// 使われないダンプを閉じられなかったことは onError に渡す。
func TestOpenViewsReportCloseError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var got []error
		o := newOpenViews(time.Minute, func(err error) { got = append(got, err) })
		broken := errors.New("dlv did not exit")
		o.add(&closeCounter{err: broken})
		time.Sleep(time.Minute)
		synctest.Wait()
		if len(got) != 1 || !errors.Is(got[0], broken) {
			t.Errorf("onError got %v, want the close error once", got)
		}
	})
}
