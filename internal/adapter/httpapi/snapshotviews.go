package httpapi

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// DefaultSnapshotViewIdle は、開いたダンプを使われないまま開いておく時間のデフォルト。
const DefaultSnapshotViewIdle = 5 * time.Minute

// closeTimeout は、開いたダンプを閉じるのを待つ上限。閉じるのはリクエストの外（時間切れ、消すとき、終わるとき）なので、
// リクエストの ctx は使わない。
const closeTimeout = 10 * time.Second

// openTimeout は、ダンプを開くのを待つ上限。開くのは、待っているすべての要求とそのあとの要求のためなので、
// 最初の要求が取り消されても続ける（リクエストの ctx の取り消しは引き継がない）。
const openTimeout = 2 * time.Minute

// viewKey は、開いたダンプを見分ける組。
type viewKey struct {
	snapshot  domain.SnapshotID
	component domain.ComponentName
}

// openView は、開いている途中か開いたダンプ。ready が閉じたら view か err が決まっている。users と timer は
// openViews.mu のもとで読み書きする。
type openView struct {
	ready chan struct{}
	view  port.SnapshotView
	err   error
	// cancel は、開いている途中なら取り消す（サーバーを終えるとき）。
	cancel context.CancelFunc
	// users は、いまこのダンプを使っている要求の数。0 のあいだだけ、時間切れで閉じる。
	users int
	timer *time.Timer
}

// openViews は、開いたダンプをキー K ごとにしばらく開いたままにする。K は、スナップショットでは
// (スナップショット, コンポーネント)、詳しく記録する関数の入口で取ったスナップショットではその ID。ダンプを開く
// （コンテナのエージェントが dlv core で開く）のは時間がかかり、まだ開いていない値の参照（Value.Ref）は開いたダンプの中で
// 使うので、goroutine の一覧、スタック、値を開く要求で同じダンプを使い回す。どの要求にも使われないまま idle が
// 過ぎたら閉じる。同じダンプを同時に開こうとしたときは、1つだけ開いてほかはそれを待つ。
type openViews[K comparable] struct {
	openFunc func(context.Context, K) (port.SnapshotView, error)
	idle     time.Duration

	mu    sync.Mutex
	views map[K]*openView
	// closed は、closeAll を呼んだこと。そのあとは開かない（開いても、閉じる機会がない）。
	closed bool
	// closing は、表から外して、まだ閉じ終えていないダンプの数。
	closing sync.WaitGroup
}

// newOpenViews は、open でダンプを開く openViews を返す。idle が 0 以下なら DefaultSnapshotViewIdle。
func newOpenViews[K comparable](open func(context.Context, K) (port.SnapshotView, error), idle time.Duration) *openViews[K] {
	if idle <= 0 {
		idle = DefaultSnapshotViewIdle
	}
	return &openViews[K]{openFunc: open, idle: idle, views: map[K]*openView{}}
}

// openSnapshotDump は、port.SnapshotReader を openViews の開く関数にする。
func openSnapshotDump(reader port.SnapshotReader) func(context.Context, viewKey) (port.SnapshotView, error) {
	return func(ctx context.Context, key viewKey) (port.SnapshotView, error) {
		return reader.Open(ctx, key.snapshot, key.component)
	}
}

// use は、key のダンプを開いて（開いていれば使い回して）f に渡す。使い回したダンプが閉じていた（f か開くのを
// 待つあいだに domain.ErrNotReady になった）ときは、それを捨てて1回だけ開き直す。開き直したダンプでは、前の
// ダンプで受け取った値の参照は使えない（LoadValue は domain.ErrNotFound を返す）。
func (o *openViews[K]) use(ctx context.Context, key K, f func(port.SnapshotView) error) error {
	var err error
	for range 2 {
		var v *openView
		v, err = o.acquire(ctx, key)
		if err == nil {
			err = f(v.view)
			o.release(key, v)
			if errors.Is(err, domain.ErrNotReady) {
				o.drop(key, v)
			}
		}
		if !errors.Is(err, domain.ErrNotReady) {
			return err
		}
	}
	return err
}

// acquire は key のダンプを開いて（開いていれば待って）使い始める。開けなかったときは覚えず、次の要求で開き直す。
func (o *openViews[K]) acquire(ctx context.Context, key K) (*openView, error) {
	v, err := o.enter(ctx, key)
	if err != nil {
		return nil, err
	}
	select {
	case <-v.ready:
	case <-ctx.Done():
		o.release(key, v)
		return nil, ctx.Err()
	}
	if v.err != nil {
		o.release(key, v)
		o.drop(key, v)
		return nil, v.err
	}
	o.mu.Lock()
	closed := o.views[key] != v
	o.mu.Unlock()
	if closed {
		// 待っているあいだに閉じられた（消されたか、終えるとき）。
		o.release(key, v)
		return nil, domain.ErrNotReady
	}
	return v, nil
}

// enter は、key のダンプ（まだなければ、開き始めたもの）を返し、使っている要求に数える。
func (o *openViews[K]) enter(ctx context.Context, key K) (*openView, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return nil, fmt.Errorf("httpapi: the server is stopping: %w", domain.ErrNotReady)
	}
	v, ok := o.views[key]
	if !ok {
		// 開くのは、この要求が取り消されても続ける（openTimeout）。
		opening, cancel := context.WithTimeout(context.WithoutCancel(ctx), openTimeout)
		v = &openView{ready: make(chan struct{}), cancel: cancel}
		o.views[key] = v
		go func() {
			defer cancel()
			v.view, v.err = o.openFunc(opening, key)
			close(v.ready)
		}()
	}
	v.users++
	if v.timer != nil {
		v.timer.Stop()
	}
	return v, nil
}

// release は使い終わったことを記し、どの要求も使っていなければ、idle のあと閉じるようにする。
func (o *openViews[K]) release(key K, v *openView) {
	o.mu.Lock()
	defer o.mu.Unlock()
	v.users--
	if v.users > 0 || o.views[key] != v {
		return
	}
	if v.timer == nil {
		v.timer = time.AfterFunc(o.idle, func() { o.expire(key, v) })
	} else {
		v.timer.Reset(o.idle)
	}
}

// expire は、時間切れのときに、まだどの要求も使っていなければ閉じる。
func (o *openViews[K]) expire(key K, v *openView) {
	o.mu.Lock()
	idle := v.users == 0 && o.takeLocked(key, v)
	o.mu.Unlock()
	if idle {
		o.closeTaken(v)
	}
}

// drop は、key がまだ v を指していれば外して閉じる。
func (o *openViews[K]) drop(key K, v *openView) {
	o.mu.Lock()
	taken := o.takeLocked(key, v)
	o.mu.Unlock()
	if taken {
		o.closeTaken(v)
	}
}

// takeLocked は、key がまだ v を指していれば表から外し、true を返す。true なら、呼んだ側が closeTaken で閉じる。外してから
// 閉じ終えるまでを closing に数えるので、closeAll は、ほかで閉じている途中のものも待てる。o.mu を持って呼ぶ。
func (o *openViews[K]) takeLocked(key K, v *openView) bool {
	if o.views[key] != v {
		return false
	}
	delete(o.views, key)
	if v.timer != nil {
		v.timer.Stop()
	}
	o.closing.Add(1)
	return true
}

// closeTaken は、takeLocked で外したダンプを閉じる。
func (o *openViews[K]) closeTaken(v *openView) {
	defer o.closing.Done()
	closeView(v)
}

// closeWhenDone は、ctx が終わったら、開いたダンプをすべて閉じる（closeAll）。閉じ終えるまでを pending に数えるので、
// サーバーを終える側は pending を待ってからプロセスを終える。待たずに終えると、閉じる要求がコンテナのエージェントに
// 届かず、dlv core と伸ばしたコアダンプが残る（#975）。
func (o *openViews[K]) closeWhenDone(ctx context.Context, pending *sync.WaitGroup) {
	pending.Add(1)
	context.AfterFunc(ctx, func() {
		defer pending.Done()
		o.closeAll()
	})
}

// closeAll は、開いたダンプをすべて閉じ、そのあとは開かないようにする（サーバーを終えるとき）。開いている途中のものは
// 取り消し、時間切れなどですでに閉じ始めていたものも、閉じ終えるまで待つ。
func (o *openViews[K]) closeAll() {
	o.mu.Lock()
	o.closed = true
	for _, v := range o.views {
		v.cancel()
	}
	o.mu.Unlock()
	o.closeMatching(func(K) bool { return true })
	o.closing.Wait()
}

// closeMatching は、match が true を返すキーの開いたダンプをすべて閉じる（スナップショットを消すときなど）。
// 使っている要求があっても閉じる（その要求の読み取りは domain.ErrNotReady になる）。
func (o *openViews[K]) closeMatching(match func(K) bool) {
	o.mu.Lock()
	var closing []*openView
	for k, v := range o.views {
		if match(k) && o.takeLocked(k, v) {
			closing = append(closing, v)
		}
	}
	o.mu.Unlock()
	// 1つが遅くても、ほかを待たせない。
	var wg sync.WaitGroup
	for _, v := range closing {
		wg.Go(func() { o.closeTaken(v) })
	}
	wg.Wait()
}

// closeView は、開いたダンプを閉じる。開いている途中なら、開き終わるのを待ってから閉じる。閉じるときのエラーは、
// 次に開き直せば済むので返さない。
func closeView(v *openView) {
	<-v.ready
	if v.view == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
	defer cancel()
	_ = v.view.Close(ctx)
}
