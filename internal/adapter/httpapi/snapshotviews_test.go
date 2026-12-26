package httpapi

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// stubReader は、開くのを gate が閉じるまで待たせ、開いた回数を数える port.SnapshotReader。
type stubReader struct {
	gate   chan struct{}
	mu     sync.Mutex
	opened int
	views  []*stubView
}

func (r *stubReader) Open(context.Context, domain.SnapshotID, domain.ComponentName) (port.SnapshotView, error) {
	if r.gate != nil {
		<-r.gate
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.opened++
	v := &stubView{}
	r.views = append(r.views, v)
	return v, nil
}

func (r *stubReader) state() (opened int, closed []bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, v := range r.views {
		closed = append(closed, v.isClosed())
	}
	return r.opened, closed
}

type stubView struct {
	mu     sync.Mutex
	closed bool
}

func (v *stubView) isClosed() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.closed
}

func (v *stubView) Goroutines(context.Context) ([]domain.Goroutine, error) {
	if v.isClosed() {
		return nil, domain.ErrNotReady
	}
	return nil, nil
}

func (v *stubView) Stack(context.Context, domain.GoroutineID, int) ([]domain.Frame, []domain.FrameValues, error) {
	return nil, nil, nil
}

func (v *stubView) LoadValue(context.Context, domain.ValueRef) (domain.Value, error) {
	return domain.Value{}, nil
}

func (v *stubView) Close(context.Context) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.closed = true
	return nil
}

func goroutines(ctx context.Context, o *openViews[viewKey], key viewKey) error {
	return o.use(ctx, key, func(v port.SnapshotView) error {
		_, err := v.Goroutines(ctx)
		return err
	})
}

var keyA = viewKey{snapshot: "s1", component: "etcd"}

// 同じダンプを同時に開こうとしても1回だけ開く。
func TestOpenViewsOpensOnce(t *testing.T) {
	r := &stubReader{gate: make(chan struct{})}
	o := newOpenViews(openSnapshotDump(r), time.Hour)
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			if err := goroutines(t.Context(), o, keyA); err != nil {
				t.Error(err)
			}
		})
	}
	time.Sleep(20 * time.Millisecond)
	close(r.gate)
	wg.Wait()
	if opened, _ := r.state(); opened != 1 {
		t.Errorf("opened %d times, want once", opened)
	}
	o.closeAll()
	if _, closed := r.state(); !closed[0] {
		t.Error("closeAll left the dump open")
	}
}

// どの要求にも使われないまま idle が過ぎたら閉じ、次の要求で開き直す。使っているあいだは閉じない。
func TestOpenViewsIdle(t *testing.T) {
	r := &stubReader{}
	o := newOpenViews(openSnapshotDump(r), 30*time.Millisecond)
	ctx := t.Context()
	err := o.use(ctx, keyA, func(v port.SnapshotView) error {
		time.Sleep(80 * time.Millisecond) // idle より長く使う
		_, err := v.Goroutines(ctx)
		return err
	})
	if err != nil {
		t.Fatalf("use while longer than idle = %v, want the dump kept open", err)
	}
	time.Sleep(100 * time.Millisecond)
	if _, closed := r.state(); !closed[0] {
		t.Fatal("the dump is still open after idle")
	}
	if err := goroutines(ctx, o, keyA); err != nil {
		t.Fatal(err)
	}
	if opened, _ := r.state(); opened != 2 {
		t.Errorf("opened %d times, want reopened once", opened)
	}
	o.closeAll()
}

// 使い回したダンプが閉じていた（domain.ErrNotReady）ときは、1回だけ開き直す。消したスナップショットのダンプは閉じる。
func TestOpenViewsReopenAndCloseSnapshot(t *testing.T) {
	r := &stubReader{}
	o := newOpenViews(openSnapshotDump(r), time.Hour)
	ctx := t.Context()
	if err := goroutines(ctx, o, keyA); err != nil {
		t.Fatal(err)
	}
	r.views[0].Close(ctx) // コンテナのエージェントが閉じた
	if err := goroutines(ctx, o, keyA); err != nil {
		t.Fatalf("after the dump was closed = %v, want reopened", err)
	}
	keyB := viewKey{snapshot: "s2", component: "etcd"}
	if err := goroutines(ctx, o, keyB); err != nil {
		t.Fatal(err)
	}
	o.closeMatching(func(k viewKey) bool { return k.snapshot == "s1" })
	opened, closed := r.state()
	if opened != 3 || !closed[1] || closed[2] {
		t.Errorf("opened %d, closed %v; want 3 opened, s1 closed and s2 open", opened, closed)
	}
	o.closeAll()
}

// 終えるときは、開いている途中のダンプを取り消して待たず、そのあとの要求では開かない。
func TestOpenViewsCloseAllStopsOpening(t *testing.T) {
	opening := make(chan struct{})
	o := newOpenViews(func(ctx context.Context, _ viewKey) (port.SnapshotView, error) {
		close(opening)
		<-ctx.Done()
		return nil, ctx.Err()
	}, time.Hour)
	done := make(chan error, 1)
	go func() { done <- goroutines(context.Background(), o, keyA) }()
	<-opening
	o.closeAll()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("a request waiting for the dump = %v, want canceled", err)
	}
	if err := goroutines(t.Context(), o, keyA); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("open after closeAll = %v, want ErrNotReady", err)
	}
}

// slowCloseView は、release が閉じるまで、閉じ終えない port.SnapshotView。
type slowCloseView struct {
	stubView
	release chan struct{}
}

func (v *slowCloseView) Close(ctx context.Context) error {
	<-v.release
	return v.stubView.Close(ctx)
}

// 終えるときは、時間切れや、消したことで閉じ始めていたダンプも、閉じ終えるまで待つ。待たずにプロセスが終わると、閉じる
// 要求がコンテナのエージェントに届かない（#975）。
func TestOpenViewsCloseAllWaitsForClosingViews(t *testing.T) {
	for name, startClose := range map[string]func(*openViews[viewKey]){
		"時間切れ": func(*openViews[viewKey]) { time.Sleep(time.Minute) },
		"消した":  func(o *openViews[viewKey]) { go o.closeMatching(func(viewKey) bool { return true }) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				v := &slowCloseView{release: make(chan struct{})}
				o := newOpenViews(func(context.Context, viewKey) (port.SnapshotView, error) { return v, nil }, time.Minute)
				if err := goroutines(t.Context(), o, keyA); err != nil {
					t.Fatal(err)
				}
				startClose(o)
				synctest.Wait()

				done := make(chan struct{})
				go func() { o.closeAll(); close(done) }()
				synctest.Wait()
				select {
				case <-done:
					t.Error("closeAll returned while a dump was still closing")
				default:
				}
				close(v.release)
				<-done
				if !v.isClosed() {
					t.Error("the dump is still open after closeAll")
				}
			})
		})
	}
}
