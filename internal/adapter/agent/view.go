package agent

import (
	"context"
	"fmt"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// RemoteView は、Box のエージェントが開いたダンプ（OpenSnapshot か OpenCapture が返した id）を、port.SnapshotView として
// 読む。バックエンドの側の実装（snapshots/agent、captures/agent）が使う。閉じたあとの読み取りには domain.ErrNotReady を
// 返す。Close は2回目以降は何もしない。
func RemoteView(a SnapshotViewAPI, id SnapshotViewID) port.SnapshotView {
	return &remoteView{agent: a, id: id}
}

type remoteView struct {
	agent SnapshotViewAPI
	id    SnapshotViewID

	mu     sync.Mutex
	closed bool
}

func (v *remoteView) open() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return fmt.Errorf("agent: view is closed: %w", domain.ErrNotReady)
	}
	return nil
}

func (v *remoteView) Goroutines(ctx context.Context) ([]domain.Goroutine, error) {
	if err := v.open(); err != nil {
		return nil, err
	}
	return v.agent.SnapshotGoroutines(ctx, v.id)
}

func (v *remoteView) Stack(ctx context.Context, g domain.GoroutineID, depth int) ([]domain.Frame, []domain.FrameValues, error) {
	if err := v.open(); err != nil {
		return nil, nil, err
	}
	return v.agent.SnapshotStack(ctx, v.id, g, depth)
}

func (v *remoteView) LoadValue(ctx context.Context, ref domain.ValueRef) (domain.Value, error) {
	if err := v.open(); err != nil {
		return domain.Value{}, err
	}
	return v.agent.SnapshotLoadValue(ctx, v.id, ref)
}

// Close は、エージェントに閉じさせる。2回目以降は何もしない。
func (v *remoteView) Close(ctx context.Context) error {
	v.mu.Lock()
	if v.closed {
		v.mu.Unlock()
		return nil
	}
	v.closed = true
	v.mu.Unlock()
	return v.agent.CloseSnapshot(ctx, v.id)
}
