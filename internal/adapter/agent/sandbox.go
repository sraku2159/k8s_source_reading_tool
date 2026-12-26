package agent

import (
	"context"
	"fmt"
	"net/netip"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Protocol は、Pod のポートのプロトコル（Kubernetes の containerPort の protocol）。
type Protocol string

const (
	ProtocolTCP  Protocol = "TCP"
	ProtocolUDP  Protocol = "UDP"
	ProtocolSCTP Protocol = "SCTP"
)

// SandboxPort は、サンドボックスの中のプログラムが待つポート（Pod のコンテナの ports の1つ）。
type SandboxPort struct {
	Name     string
	Protocol Protocol
	Port     int32
}

// SandboxSpec は、サンドボックスを作る Pod。
type SandboxSpec struct {
	// UID は Pod の metadata.uid。サンドボックスを見分ける。同じ名前で作り直した Pod は別のサンドボックスになる。
	UID       string
	Namespace string
	Name      string
	Ports     []SandboxPort
}

// Validate は、spec が正しくなければ domain.ErrInvalidArgument を包んだエラーを返す。
func (s SandboxSpec) Validate() error {
	if s.UID == "" || s.Name == "" {
		return fmt.Errorf("sandbox: no pod uid or name: %w", domain.ErrInvalidArgument)
	}
	for _, p := range s.Ports {
		switch p.Protocol {
		case ProtocolTCP, ProtocolUDP, ProtocolSCTP:
		default:
			return fmt.Errorf("sandbox %s: unknown protocol %q: %w", s.UID, p.Protocol, domain.ErrInvalidArgument)
		}
		if p.Port < 1 || p.Port > 65535 {
			return fmt.Errorf("sandbox %s: port %d out of range: %w", s.UID, p.Port, domain.ErrInvalidArgument)
		}
	}
	return nil
}

// Sandbox は、作ったサンドボックス。
type Sandbox struct {
	Spec SandboxSpec
	// IP は、サンドボックスの network namespace の IP（Pod の status.podIP にする）。
	IP netip.Addr
}

// SandboxAPI は、模擬する Node の Box のエージェントが受け持つ、Pod のサンドボックス（network namespace、veth、
// Node の podCIDR からの IP、ポートで待つプログラム）の操作（docs/decisions/0024-pod-sandbox-and-node-runtime.md）。
// API とは別にし、Node の Box のエージェントだけが持つ。
type SandboxAPI interface {
	// CreateSandbox は、spec のサンドボックスを作り、それを返す。同じ UID のサンドボックスがあれば、作らずにそれを返す。
	// spec が正しくなければ domain.ErrInvalidArgument を返す。
	CreateSandbox(ctx context.Context, spec SandboxSpec) (Sandbox, error)
	// DeleteSandbox は、uid のサンドボックスを消す。なければ何もしない。
	DeleteSandbox(ctx context.Context, uid string) error
	// ListSandboxes は、今あるサンドボックスをすべて返す。順番は決めない。
	ListSandboxes(ctx context.Context) ([]Sandbox, error)
}
