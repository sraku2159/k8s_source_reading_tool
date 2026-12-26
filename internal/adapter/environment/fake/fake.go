// Package fake は port.Environment（実行環境の提供者）のフェイク実装。コンテナは作らず、作ったコンテナの定義と状態だけを持つ。
package fake

import (
	"context"
	"fmt"
	"net"
	"slices"
	"strconv"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Environment は port.Environment のフェイク実装。コンテナとマシンのどちらのコンテナも作ったことにする。
// エージェントのつなぎ先は <コンテナの名前>:<AgentPort>、UI は 127.0.0.1:<UIPort>、Box.HostPorts は 127.0.0.1:<ポート> にする。
type Environment struct {
	mu        sync.Mutex
	boxes     map[string]domain.Box
	creds     map[string]domain.AgentCredentials
	createErr error
}

var _ port.Environment = (*Environment)(nil)

// New は Environment を返す。
func New() *Environment {
	return &Environment{boxes: map[string]domain.Box{}, creds: map[string]domain.AgentCredentials{}}
}

// FailCreate は、これからの Create が何も作らずに err を返すようにする。nil なら元に戻す。
func (e *Environment) FailCreate(err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.createErr = err
}

// Boxes は、作ったコンテナの名前を名前の順に返す。
func (e *Environment) Boxes() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []string
	for name := range e.boxes {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// Credentials は、コンテナ name のエージェントに最後に置いた証明書と鍵を返す。なければ false。
func (e *Environment) Credentials(name string) (domain.AgentCredentials, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	c, ok := e.creds[name]
	return c, ok
}

// Create は port.Environment を満たす。set.Credentials をコンテナごとに覚え、前のものと置き換える。定義が変わったコンテナは
// 作り直す（新しい定義で覚え直す）。
func (e *Environment) Create(_ context.Context, set domain.BoxSet) (domain.Endpoints, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.createErr != nil {
		return domain.Endpoints{}, e.createErr
	}
	for _, b := range set.Boxes {
		if b.Kind != domain.BoxContainer && b.Kind != domain.BoxMachine {
			return domain.Endpoints{}, fmt.Errorf("fake environment: box %q has unknown kind %q: %w", b.Name, b.Kind, domain.ErrInvalidArgument)
		}
	}
	ep := domain.Endpoints{Agents: map[string]string{}}
	for _, b := range set.Boxes {
		for _, p := range b.HostPorts {
			if ep.HostPorts == nil {
				ep.HostPorts = map[int]string{}
			}
			ep.HostPorts[p] = net.JoinHostPort("127.0.0.1", strconv.Itoa(p))
		}
		e.boxes[b.Name] = b
		if c, ok := set.Credentials[b.Name]; ok {
			e.creds[b.Name] = c
		} else {
			delete(e.creds, b.Name)
		}
		ep.Agents[b.Name] = net.JoinHostPort(b.Name, strconv.Itoa(set.AgentPort))
	}
	if set.UIPort != 0 {
		ep.UI = net.JoinHostPort("127.0.0.1", strconv.Itoa(set.UIPort))
	}
	return ep, nil
}

// Destroy は port.Environment を満たす。フェイクはボリュームを持たないので、scope によらずコンテナを消す。
func (e *Environment) Destroy(_ context.Context, set domain.BoxSet, _ domain.DestroyScope) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, b := range set.Boxes {
		delete(e.boxes, b.Name)
		delete(e.creds, b.Name)
	}
	return nil
}

// Status は port.Environment を満たす。
func (e *Environment) Status(_ context.Context, set domain.BoxSet) (map[string]domain.BoxState, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := map[string]domain.BoxState{}
	for _, b := range set.Boxes {
		out[b.Name] = domain.BoxNotCreated
		if _, ok := e.boxes[b.Name]; ok {
			out[b.Name] = domain.BoxRunning
		}
	}
	return out, nil
}
