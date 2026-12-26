// Package fake は port.ObjectWatcher のフェイク実装。Change で渡した変更を、見ている人に流す。
package fake

import (
	"context"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Watcher は port.ObjectWatcher のフェイク実装。
type Watcher struct {
	mu       sync.Mutex
	watchers map[*watcher]struct{}
	now      func() time.Time
}

type watcher struct {
	namespace string
	ch        chan domain.ObjectChange
	done      <-chan struct{}
}

var _ port.ObjectWatcher = (*Watcher)(nil)

// New は Watcher を返す。now は変更を受け取った時刻を決める。nil なら time.Now。
func New(now func() time.Time) *Watcher {
	if now == nil {
		now = time.Now
	}
	return &Watcher{watchers: map[*watcher]struct{}{}, now: now}
}

// WatchChanges は port.ObjectWatcher を満たす。
func (w *Watcher) WatchChanges(ctx context.Context, namespace string) (<-chan domain.ObjectChange, error) {
	wt := &watcher{namespace: namespace, ch: make(chan domain.ObjectChange, 64), done: ctx.Done()}
	w.mu.Lock()
	w.watchers[wt] = struct{}{}
	w.mu.Unlock()
	go func() {
		<-ctx.Done()
		w.mu.Lock()
		delete(w.watchers, wt)
		close(wt.ch)
		w.mu.Unlock()
	}()
	return wt.ch, nil
}

// Change は、obj が変わったことを、obj の namespace を見ている人（すべての namespace を見ている人を含む）に
// 流す。受け取った時刻は now の値。見ている人が受け取れずに溜まっていれば、受け取るか見終わるまで待つ。
func (w *Watcher) Change(obj domain.ObjectRef) {
	w.mu.Lock()
	defer w.mu.Unlock()
	c := domain.ObjectChange{Object: obj, At: w.now()}
	for wt := range w.watchers {
		if wt.namespace != "" && wt.namespace != obj.Namespace {
			continue
		}
		select {
		case wt.ch <- c:
		case <-wt.done:
		}
	}
}

// Watching は、いま見ている人の数を返す。
func (w *Watcher) Watching() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.watchers)
}
