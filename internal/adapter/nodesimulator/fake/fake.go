// Package fake は port.NodeSimulator の偽の実装。kube-apiserver につながず、模擬する Node の状態を手元に持つ。
package fake

import (
	"context"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Node は、模擬する Node の状態。
type Node struct {
	Ready        bool
	Schedulable  bool
	LeaseRenewed time.Time
}

// Simulator は port.NodeSimulator の偽の実装。
type Simulator struct {
	mu    sync.Mutex
	now   func() time.Time
	node  *Node
	err   error
	syncs int
}

var _ port.NodeSimulator = (*Simulator)(nil)

// New は、Node のない Simulator を返す。
func New() *Simulator { return &Simulator{now: time.Now} }

// Sync は port.NodeSimulator を満たす。Fail で誤りを決めていれば、何も変えずにそれを返す。
func (s *Simulator) Sync(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncs++
	if s.err != nil {
		return s.err
	}
	s.node = &Node{Ready: true, Schedulable: true, LeaseRenewed: s.now()}
	return nil
}

// Fail は、以降の Sync が err を返すようにする。nil なら成功に戻す。
func (s *Simulator) Fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
}

// Syncs は、Sync が呼ばれた回数を返す。
func (s *Simulator) Syncs() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.syncs
}

// Observe は、模擬する Node の今の状態を返す。Node がなければ false。
func (s *Simulator) Observe(context.Context) (Node, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.node == nil {
		return Node{}, false
	}
	return *s.node, true
}

// MarkNotReady は、Node の Ready を外す。Node がなければ何もしない。
func (s *Simulator) MarkNotReady(context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.node != nil {
		s.node.Ready = false
	}
}

// Remove は Node と Lease を消す。
func (s *Simulator) Remove(context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.node = nil
}
