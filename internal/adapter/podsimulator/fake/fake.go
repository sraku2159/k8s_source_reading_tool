// Package fake は port.PodSimulator のフェイク実装。kube-apiserver と Node のエージェントにつながず、Pod と
// サンドボックスの状態を手元に持つ。
package fake

import (
	"context"
	"net/netip"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Placement は、Pod の割り当て先。
type Placement int

const (
	// Unassigned は、どの Node にも割り当てない。
	Unassigned Placement = iota
	// OnNode は、模擬する Node に割り当てる。
	OnNode
	// OnOtherNode は、模擬する Node とは別の Node に割り当てる。
	OnOtherNode
)

// Status は、Pod の status。
type Status struct {
	IP      string
	Running bool
	Ready   bool
}

type pod struct {
	placement Placement
	status    Status
}

// Simulator は port.PodSimulator のフェイク実装。
type Simulator struct {
	mu        sync.Mutex
	pods      map[string]*pod
	sandboxes map[string]netip.Addr
	nextIP    netip.Addr
	err       error
	syncs     int
}

var _ port.PodSimulator = (*Simulator)(nil)

// New は、Pod もサンドボックスもない Simulator を返す。IP は 10.244.0.2 から順に配る。
func New() *Simulator {
	return &Simulator{
		pods:      map[string]*pod{},
		sandboxes: map[string]netip.Addr{},
		nextIP:    netip.MustParseAddr("10.244.0.2"),
	}
}

// Sync は port.PodSimulator を満たす。Fail でエラーを決めていれば、何も変えずにそれを返す。
func (s *Simulator) Sync(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncs++
	if s.err != nil {
		return s.err
	}
	for name := range s.sandboxes {
		if p, ok := s.pods[name]; !ok || p.placement != OnNode {
			delete(s.sandboxes, name)
		}
	}
	for name, p := range s.pods {
		if p.placement != OnNode {
			continue
		}
		ip, ok := s.sandboxes[name]
		if !ok {
			ip = s.nextIP
			s.nextIP = s.nextIP.Next()
			s.sandboxes[name] = ip
		}
		p.status = Status{IP: ip.String(), Running: true, Ready: true}
	}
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

// AddPod は、status の空の Pod を、placement の Node に割り当てて作る。
func (s *Simulator) AddPod(_ context.Context, name string, placement Placement) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pods[name] = &pod{placement: placement}
}

// DeletePod は Pod を消す。サンドボックスは次の Sync で消える。
func (s *Simulator) DeletePod(_ context.Context, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pods, name)
}

// Observe は、Pod の今の status を返す。Pod がなければ false。
func (s *Simulator) Observe(_ context.Context, name string) (Status, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.pods[name]
	if !ok {
		return Status{}, false
	}
	return p.status, true
}

// HasSandbox は、Pod のサンドボックスがあれば true を返す。
func (s *Simulator) HasSandbox(_ context.Context, name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.sandboxes[name]
	return ok
}
