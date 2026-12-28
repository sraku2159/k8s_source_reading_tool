package agent

import (
	"context"
	"fmt"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// NetID は、エージェントの中の接続の観測のアタッチ（port.NetSession）を指す。
type NetID string

// NetAPI は、Box の network namespace での接続の観測（docs/decisions/0030-service-access-events.md の案D）。
// アタッチする相手はプロセスではなく、Box に置いたコンポーネントのコンテナの network namespace なので、
// コンポーネントの名前でアタッチする。Box に置いていないコンポーネントと、知らない ID（外したものを含む）には
// domain.ErrNotFound を返す。
type NetAPI interface {
	// AttachNet は、component のコンテナの network namespace に接続の観測をアタッチし、その ID を返す。
	AttachNet(ctx context.Context, component domain.ComponentName) (NetID, error)
	// NetEvents は port.NetSession.Events のチャネルを返す。チャネルは DetachNet で閉じる。ctx は TraceEvents と同じ。
	// 読まなかった観測はアタッチの中に残り、溜めきれない分は NetObserver が Lost で知らせる。
	NetEvents(ctx context.Context, id NetID) (Feed[domain.NetEvent], error)
	// DetachNet は port.NetSession.Detach をして、ID を忘れる。
	DetachNet(ctx context.Context, id NetID) error
}

// AttachNet は NetAPI を満たす。
func (a *Agent) AttachNet(ctx context.Context, component domain.ComponentName) (NetID, error) {
	if a.cfg.Net == nil {
		return "", fmt.Errorf("agent: no net observer in this box: %w", domain.ErrNotReady)
	}
	if err := a.check(component); err != nil {
		return "", err
	}
	s, err := a.cfg.Net.Attach(ctx, component)
	if err != nil {
		return "", err
	}
	return keep(ctx, a.nets.add(s), a.DetachNet)
}

// NetEvents は NetAPI を満たす。
func (a *Agent) NetEvents(_ context.Context, id NetID) (Feed[domain.NetEvent], error) {
	s, err := a.nets.get(id)
	if err != nil {
		return Feed[domain.NetEvent]{}, err
	}
	return Feed[domain.NetEvent]{C: s.Events()}, nil
}

// DetachNet は NetAPI を満たす。
func (a *Agent) DetachNet(ctx context.Context, id NetID) error {
	s, err := a.nets.take(id)
	if err != nil {
		return err
	}
	return s.Detach(ctx)
}
