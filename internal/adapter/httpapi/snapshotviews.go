package httpapi

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// DefaultSnapshotViewIdle は、開いたダンプを使われないまま開いておく時間の既定。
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
	// users は、いまこのダンプを使っている要求の数。0 のあいだだけ、時間切れで閉じる。
	users int
	timer *time.Timer
}

// openViews は、開いたダンプを (スナップショット, コンポーネント) ごとにしばらく開いたままにする。ダンプを開く
// （箱のエージェントが dlv core で開く）のは時間がかかり、まだ開いていない値の参照（Value.Ref）は開いたダンプの中で
// 使うので、goroutine の一覧、スタック、値を開く要求で同じダンプを使い回す。どの要求にも使われないまま idle が
// 過ぎたら閉じる。同じダンプを同時に開こうとしたときは、1つだけ開いてほかはそれを待つ。
type openViews struct {
	reader port.SnapshotReader
	idle   time.Duration

	mu    sync.Mutex
	views map[viewKey]*openView
}

func newOpenViews(reader port.SnapshotReader, idle time.Duration) *openViews {
	if idle <= 0 {
		idle = DefaultSnapshotViewIdle
	}
	return &openViews{reader: reader, idle: idle, views: map[viewKey]*openView{}}
}

// use は、key のダンプを開いて（開いていれば使い回して）f に渡す。使い回したダンプが閉じていた（f か開くのを
// 待つあいだに domain.ErrNotReady になった）ときは、それを捨てて1回だけ開き直す。開き直したダンプでは、前の
// ダンプで受け取った値の参照は使えない（LoadValue は domain.ErrNotFound を返す）。
func (o *openViews) use(ctx context.Context, key viewKey, f func(port.SnapshotView) error) error {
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
func (o *openViews) acquire(ctx context.Context, key viewKey) (*openView, error) {
	o.mu.Lock()
	v, ok := o.views[key]
	if !ok {
		v = &openView{ready: make(chan struct{})}
		o.views[key] = v
	}
	v.users++
	if v.timer != nil {
		v.timer.Stop()
	}
	o.mu.Unlock()

	if !ok {
		// 開くのは、この要求が取り消されても続ける（openTimeout）。
		go func() {
			v.view, v.err = o.open(ctx, key)
			close(v.ready)
		}()
	}
	select {
	case <-v.ready:
	case <-ctx.Done():
		o.release(key, v)
		return nil, ctx.Err()
	}
	if v.err != nil {
		o.release(key, v)
		o.forget(key, v)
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

func (o *openViews) open(ctx context.Context, key viewKey) (port.SnapshotView, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), openTimeout)
	defer cancel()
	return o.reader.Open(ctx, key.snapshot, key.component)
}

// release は使い終わったことを記し、どの要求も使っていなければ、idle のあと閉じるようにする。
func (o *openViews) release(key viewKey, v *openView) {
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
func (o *openViews) expire(key viewKey, v *openView) {
	o.mu.Lock()
	idle := o.views[key] == v && v.users == 0
	if idle {
		delete(o.views, key)
	}
	o.mu.Unlock()
	if idle {
		closeView(v)
	}
}

// forget は、key がまだ v を指していれば外す。外したら true。
func (o *openViews) forget(key viewKey, v *openView) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.views[key] != v {
		return false
	}
	delete(o.views, key)
	if v.timer != nil {
		v.timer.Stop()
	}
	return true
}

// drop は、key がまだ v を指していれば外して閉じる。
func (o *openViews) drop(key viewKey, v *openView) {
	if o.forget(key, v) {
		closeView(v)
	}
}

// closeSnapshot は、スナップショット id の開いたダンプをすべて閉じる（スナップショットを消すとき）。使っている
// 要求があっても閉じる（その要求の読み取りは domain.ErrNotReady になる）。
func (o *openViews) closeSnapshot(id domain.SnapshotID) {
	o.closeMatching(func(k viewKey) bool { return k.snapshot == id })
}

// closeAll は、開いたダンプをすべて閉じる（サーバーを終えるとき）。
func (o *openViews) closeAll() {
	o.closeMatching(func(viewKey) bool { return true })
}

func (o *openViews) closeMatching(match func(viewKey) bool) {
	o.mu.Lock()
	var closing []*openView
	for k, v := range o.views {
		if match(k) {
			delete(o.views, k)
			if v.timer != nil {
				v.timer.Stop()
			}
			closing = append(closing, v)
		}
	}
	o.mu.Unlock()
	for _, v := range closing {
		closeView(v)
	}
}

// closeView は、開いたダンプを閉じる。開いている途中なら、開き終わるのを待ってから閉じる。閉じるときの誤りは、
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
