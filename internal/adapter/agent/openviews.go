package agent

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// DefaultViewIdle は、開いたダンプを、読む操作が来ないまま開いておく長さのデフォルト。ふつうはバックエンドが先に
// 閉じる（httpapi.DefaultSnapshotViewIdle）。エージェントが閉じるのは、バックエンドが閉じずにいなくなったときや、
// 開いた答えがバックエンドに届かなかったときなので、バックエンドの時間より長くする。開いたダンプ1つにつき、dlv core の
// プロセスと、伸ばしたコアダンプ（約 1.4 GB）が残る（#975）。
const DefaultViewIdle = 10 * time.Minute

// viewCloseTimeout は、使われないダンプを閉じるのを待つ上限。
const viewCloseTimeout = 10 * time.Second

// openViews は、エージェントが開いたダンプ（スナップショットと、詳しく記録する関数のスナップショット）を、推測できない
// ID で引く表。どの操作も使わないまま idle が過ぎたダンプは、閉じて表から外す。
type openViews struct {
	idle time.Duration
	// onError は、使われないダンプを閉じるときのエラーを受け取る。
	onError func(error)

	mu    sync.Mutex
	views map[SnapshotViewID]*openView
	// expiring は、使われないダンプを閉じている途中の goroutine。
	expiring sync.WaitGroup
}

// openView は、開いたダンプ1つ。users と timer は openViews.mu のもとで読み書きする。
type openView struct {
	view port.SnapshotView
	// users は、いまこのダンプを使っている操作の数。0 のあいだだけ timer を動かす。
	users int
	timer *time.Timer
}

// newOpenViews は openViews を返す。idle が 0 以下なら DefaultViewIdle、onError が nil ならエラーを捨てる。
func newOpenViews(idle time.Duration, onError func(error)) *openViews {
	if idle <= 0 {
		idle = DefaultViewIdle
	}
	if onError == nil {
		onError = func(error) {}
	}
	return &openViews{idle: idle, onError: onError, views: map[SnapshotViewID]*openView{}}
}

// add は、開いたダンプ v を置き、その ID を返す。
func (o *openViews) add(v port.SnapshotView) SnapshotViewID {
	id := SnapshotViewID(newID())
	o.mu.Lock()
	defer o.mu.Unlock()
	o.views[id] = &openView{view: v, timer: time.AfterFunc(o.idle, func() { o.expire(id) })}
	return id
}

// use は、ダンプ id を f に渡す。f が戻るまでは、時間がたっても閉じない。開いていない id には domain.ErrNotReady を返す。
func (o *openViews) use(id SnapshotViewID, f func(port.SnapshotView) error) error {
	v, ok := o.acquire(id)
	if !ok {
		return fmt.Errorf("agent: snapshot view %q is not open: %w", id, domain.ErrNotReady)
	}
	defer o.release(v)
	return f(v.view)
}

func (o *openViews) acquire(id SnapshotViewID) (*openView, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	v, ok := o.views[id]
	if !ok {
		return nil, false
	}
	v.users++
	v.timer.Stop()
	return v, true
}

// release は使い終わったことを記し、ほかに使っている操作がなければ、閉じるまでの時間を初めから測り直す。使っている
// あいだに表から外れていれば、timer が動いても expire は何もしない。
func (o *openViews) release(v *openView) {
	o.mu.Lock()
	defer o.mu.Unlock()
	v.users--
	if v.users == 0 {
		v.timer.Reset(o.idle)
	}
}

// expire は、時間切れのダンプ id を、使っている操作がなければ閉じて表から外す。
func (o *openViews) expire(id SnapshotViewID) {
	o.mu.Lock()
	v, ok := o.views[id]
	if !ok || v.users > 0 {
		o.mu.Unlock()
		return
	}
	delete(o.views, id)
	o.expiring.Add(1)
	o.mu.Unlock()
	defer o.expiring.Done()

	ctx, cancel := context.WithTimeout(context.Background(), viewCloseTimeout)
	defer cancel()
	if err := v.view.Close(ctx); err != nil {
		o.onError(fmt.Errorf("agent: close the unused snapshot view %q: %w", id, err))
	}
}

// close は、ダンプ id を閉じて表から外す。使っている操作があっても閉じる。開いていない id には domain.ErrNotFound を返す。
func (o *openViews) close(ctx context.Context, id SnapshotViewID) error {
	o.mu.Lock()
	v, ok := o.views[id]
	delete(o.views, id)
	o.mu.Unlock()
	if !ok {
		return fmt.Errorf("agent: snapshot view %q: %w", id, domain.ErrNotFound)
	}
	v.timer.Stop()
	return v.view.Close(ctx)
}

// closeAll は、開いているダンプをすべて閉じる。使われないダンプを閉じている途中なら、その終わりも待つ。
func (o *openViews) closeAll(ctx context.Context) error {
	o.mu.Lock()
	views := o.views
	o.views = map[SnapshotViewID]*openView{}
	o.mu.Unlock()
	var errs []error
	for _, v := range views {
		v.timer.Stop()
		errs = append(errs, v.view.Close(ctx))
	}
	o.expiring.Wait()
	return errors.Join(errs...)
}
