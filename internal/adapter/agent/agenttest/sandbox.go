package agenttest

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"sync"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Sandboxes は、メモリの上だけでサンドボックスを持つ agent.SandboxAPI のフェイク実装。IP は 10.244.0.2 から順に配る。
type Sandboxes struct {
	mu     sync.Mutex
	byUID  map[string]agent.Sandbox
	nextIP netip.Addr
}

var _ agent.SandboxAPI = (*Sandboxes)(nil)

// NewSandboxes は、サンドボックスのない Sandboxes を返す。
func NewSandboxes() *Sandboxes {
	return &Sandboxes{byUID: map[string]agent.Sandbox{}, nextIP: netip.MustParseAddr("10.244.0.2")}
}

// CreateSandbox は agent.SandboxAPI を満たす。
func (s *Sandboxes) CreateSandbox(_ context.Context, spec agent.SandboxSpec) (agent.Sandbox, error) {
	if err := spec.Validate(); err != nil {
		return agent.Sandbox{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if sb, ok := s.byUID[spec.UID]; ok {
		return sb, nil
	}
	sb := agent.Sandbox{Spec: spec, IP: s.nextIP}
	s.nextIP = s.nextIP.Next()
	s.byUID[spec.UID] = sb
	return sb, nil
}

// DeleteSandbox は agent.SandboxAPI を満たす。
func (s *Sandboxes) DeleteSandbox(_ context.Context, uid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.byUID, uid)
	return nil
}

// ListSandboxes は agent.SandboxAPI を満たす。
func (s *Sandboxes) ListSandboxes(context.Context) ([]agent.Sandbox, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]agent.Sandbox, 0, len(s.byUID))
	for _, sb := range s.byUID {
		out = append(out, sb)
	}
	return out, nil
}

// RunSandboxAPI は、agent.SandboxAPI の実装が共通に通すテスト。フェイク実装、通信の実装、Node の Box の本物の実装が使う。
// newAPI は、テストごとにサンドボックスのない実装を返す。
func RunSandboxAPI(t *testing.T, newAPI func(t *testing.T) agent.SandboxAPI) {
	t.Helper()
	spec := func(uid, name string) agent.SandboxSpec {
		return agent.SandboxSpec{UID: uid, Namespace: "default", Name: name,
			Ports: []agent.SandboxPort{{Name: "http", Protocol: agent.ProtocolTCP, Port: 8080}}}
	}
	create := func(t *testing.T, api agent.SandboxAPI, s agent.SandboxSpec) agent.Sandbox {
		t.Helper()
		sb, err := api.CreateSandbox(t.Context(), s)
		if err != nil {
			t.Fatalf("CreateSandbox(%s): %v", s.UID, err)
		}
		if !sb.IP.IsValid() {
			t.Fatalf("CreateSandbox(%s) gave no IP", s.UID)
		}
		if !specEqual(sb.Spec, s) {
			t.Fatalf("CreateSandbox(%s) = %+v, want spec %+v", s.UID, sb.Spec, s)
		}
		return sb
	}
	uids := func(t *testing.T, api agent.SandboxAPI) []string {
		t.Helper()
		list, err := api.ListSandboxes(t.Context())
		if err != nil {
			t.Fatalf("ListSandboxes: %v", err)
		}
		out := make([]string, 0, len(list))
		for _, sb := range list {
			out = append(out, sb.Spec.UID)
		}
		slices.Sort(out)
		return out
	}

	t.Run("CreateAndList", func(t *testing.T) {
		api := newAPI(t)
		if got := uids(t, api); len(got) != 0 {
			t.Fatalf("sandboxes before CreateSandbox = %v", got)
		}
		create(t, api, spec("u1", "a"))
		if got := uids(t, api); !slices.Equal(got, []string{"u1"}) {
			t.Errorf("sandboxes = %v, want [u1]", got)
		}
	})

	t.Run("CreateIsIdempotent", func(t *testing.T) {
		api := newAPI(t)
		first := create(t, api, spec("u1", "a"))
		second := create(t, api, spec("u1", "a"))
		if first.IP != second.IP {
			t.Errorf("IP = %v, then %v; want the same sandbox", first.IP, second.IP)
		}
		if got := uids(t, api); !slices.Equal(got, []string{"u1"}) {
			t.Errorf("sandboxes = %v, want [u1]", got)
		}
	})

	t.Run("GivesEachSandboxItsOwnIP", func(t *testing.T) {
		api := newAPI(t)
		a := create(t, api, spec("u1", "a"))
		// 同じ名前で作り直した Pod は UID が変わり、別のサンドボックスになる。
		b := create(t, api, spec("u2", "a"))
		if a.IP == b.IP {
			t.Errorf("both sandboxes have IP %v", a.IP)
		}
	})

	t.Run("Delete", func(t *testing.T) {
		api := newAPI(t)
		create(t, api, spec("u1", "a"))
		create(t, api, spec("u2", "b"))
		if err := api.DeleteSandbox(t.Context(), "u1"); err != nil {
			t.Fatalf("DeleteSandbox: %v", err)
		}
		if got := uids(t, api); !slices.Equal(got, []string{"u2"}) {
			t.Errorf("sandboxes = %v, want [u2]", got)
		}
		if err := api.DeleteSandbox(t.Context(), "u1"); err != nil {
			t.Errorf("DeleteSandbox of a deleted sandbox: %v, want nil", err)
		}
	})

	t.Run("RejectsInvalidSpec", func(t *testing.T) {
		api := newAPI(t)
		badPort := func(p agent.SandboxPort) agent.SandboxSpec {
			s := spec("u1", "a")
			s.Ports = []agent.SandboxPort{p}
			return s
		}
		cases := map[string]agent.SandboxSpec{
			"no uid":         spec("", "a"),
			"no name":        spec("u1", ""),
			"port 0":         badPort(agent.SandboxPort{Protocol: agent.ProtocolTCP, Port: 0}),
			"port 65536":     badPort(agent.SandboxPort{Protocol: agent.ProtocolTCP, Port: 65536}),
			"unknown proto":  badPort(agent.SandboxPort{Protocol: "ICMP", Port: 80}),
			"empty protocol": badPort(agent.SandboxPort{Port: 80}),
		}
		for name, s := range cases {
			if _, err := api.CreateSandbox(t.Context(), s); !errors.Is(err, domain.ErrInvalidArgument) {
				t.Errorf("%s: CreateSandbox = %v, want ErrInvalidArgument", name, err)
			}
		}
		if got := uids(t, api); len(got) != 0 {
			t.Errorf("sandboxes after invalid specs = %v", got)
		}
	})
}

func specEqual(a, b agent.SandboxSpec) bool {
	return a.UID == b.UID && a.Namespace == b.Namespace && a.Name == b.Name && slices.Equal(a.Ports, b.Ports)
}
