package agentrpc

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	agentv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/agent/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/agent/v1/agentv1connect"
)

// NewSandboxHandler は、api を Connect の SandboxService として受け付けるハンドラと、それを置くパスを返す。
// 模擬する Node の Box のエージェントだけが、NewServer と同じ mTLS のサーバーに置く。
func NewSandboxHandler(api agent.SandboxAPI) (string, http.Handler) {
	return agentv1connect.NewSandboxServiceHandler(&sandboxServer{api: api})
}

type sandboxServer struct{ api agent.SandboxAPI }

var _ agentv1connect.SandboxServiceHandler = (*sandboxServer)(nil)

func (s *sandboxServer) CreateSandbox(ctx context.Context, req *connect.Request[agentv1.CreateSandboxRequest]) (*connect.Response[agentv1.CreateSandboxResponse], error) {
	spec, err := sandboxSpecFromProto(req.Msg.GetSpec())
	if err != nil {
		return nil, toConnectError(err)
	}
	sb, err := s.api.CreateSandbox(ctx, spec)
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&agentv1.CreateSandboxResponse{Sandbox: sandboxToProto(sb)}), nil
}

func (s *sandboxServer) DeleteSandbox(ctx context.Context, req *connect.Request[agentv1.DeleteSandboxRequest]) (*connect.Response[agentv1.DeleteSandboxResponse], error) {
	return reply(&agentv1.DeleteSandboxResponse{}, s.api.DeleteSandbox(ctx, req.Msg.GetUid()))
}

func (s *sandboxServer) ListSandboxes(ctx context.Context, _ *connect.Request[agentv1.ListSandboxesRequest]) (*connect.Response[agentv1.ListSandboxesResponse], error) {
	list, err := s.api.ListSandboxes(ctx)
	if err != nil {
		return nil, toConnectError(err)
	}
	out := make([]*agentv1.Sandbox, 0, len(list))
	for _, sb := range list {
		out = append(out, sandboxToProto(sb))
	}
	return connect.NewResponse(&agentv1.ListSandboxesResponse{Sandboxes: out}), nil
}

// SandboxClient は、ネットワークの向こうの Node の Box のエージェントを agent.SandboxAPI として使うクライアント。
type SandboxClient struct {
	rpc agentv1connect.SandboxServiceClient
}

var _ agent.SandboxAPI = (*SandboxClient)(nil)

// NewSandboxClient は cfg の SandboxClient を返す。cfg.HeartbeatTimeout は使わない（ストリームを持たないため）。
func NewSandboxClient(cfg ClientConfig) (*SandboxClient, error) {
	if cfg.HTTPClient == nil || cfg.BaseURL == "" {
		return nil, fmt.Errorf("sandbox client: no HTTP client or base URL: %w", domain.ErrInvalidArgument)
	}
	return &SandboxClient{rpc: agentv1connect.NewSandboxServiceClient(cfg.HTTPClient, cfg.BaseURL)}, nil
}

// CreateSandbox は agent.SandboxAPI を満たす。
func (c *SandboxClient) CreateSandbox(ctx context.Context, spec agent.SandboxSpec) (agent.Sandbox, error) {
	res, err := call(ctx, c.rpc.CreateSandbox, &agentv1.CreateSandboxRequest{Spec: sandboxSpecToProto(spec)})
	if err != nil {
		return agent.Sandbox{}, err
	}
	return sandboxFromProto(res.GetSandbox())
}

// DeleteSandbox は agent.SandboxAPI を満たす。
func (c *SandboxClient) DeleteSandbox(ctx context.Context, uid string) error {
	_, err := call(ctx, c.rpc.DeleteSandbox, &agentv1.DeleteSandboxRequest{Uid: uid})
	return err
}

// ListSandboxes は agent.SandboxAPI を満たす。
func (c *SandboxClient) ListSandboxes(ctx context.Context) ([]agent.Sandbox, error) {
	res, err := call(ctx, c.rpc.ListSandboxes, &agentv1.ListSandboxesRequest{})
	if err != nil {
		return nil, err
	}
	out := make([]agent.Sandbox, 0, len(res.GetSandboxes()))
	for _, m := range res.GetSandboxes() {
		sb, err := sandboxFromProto(m)
		if err != nil {
			return nil, err
		}
		out = append(out, sb)
	}
	return out, nil
}

var protocolToProto = map[agent.Protocol]agentv1.SandboxProtocol{
	agent.ProtocolTCP:  agentv1.SandboxProtocol_SANDBOX_PROTOCOL_TCP,
	agent.ProtocolUDP:  agentv1.SandboxProtocol_SANDBOX_PROTOCOL_UDP,
	agent.ProtocolSCTP: agentv1.SandboxProtocol_SANDBOX_PROTOCOL_SCTP,
}

// protocolFromProto は protocolToProto の逆。知らない値（UNSPECIFIED を含む）は空のプロトコルにし、Validate で断る。
func protocolFromProto(p agentv1.SandboxProtocol) agent.Protocol {
	for k, v := range protocolToProto {
		if v == p {
			return k
		}
	}
	return ""
}

func sandboxSpecToProto(s agent.SandboxSpec) *agentv1.SandboxSpec {
	ports := make([]*agentv1.SandboxPort, 0, len(s.Ports))
	for _, p := range s.Ports {
		ports = append(ports, &agentv1.SandboxPort{Name: p.Name, Protocol: protocolToProto[p.Protocol], Port: p.Port})
	}
	return &agentv1.SandboxSpec{Uid: s.UID, Namespace: s.Namespace, Name: s.Name, Ports: ports}
}

// sandboxSpecFromProto は、m を agent.SandboxSpec に戻す。spec がなければ domain.ErrInvalidArgument を返す。
// 中身の検査は SandboxAPI の実装（Validate）がする。
func sandboxSpecFromProto(m *agentv1.SandboxSpec) (agent.SandboxSpec, error) {
	if m == nil {
		return agent.SandboxSpec{}, fmt.Errorf("sandbox: no spec: %w", domain.ErrInvalidArgument)
	}
	var ports []agent.SandboxPort
	for _, p := range m.GetPorts() {
		ports = append(ports, agent.SandboxPort{Name: p.GetName(), Protocol: protocolFromProto(p.GetProtocol()), Port: p.GetPort()})
	}
	return agent.SandboxSpec{UID: m.GetUid(), Namespace: m.GetNamespace(), Name: m.GetName(), Ports: ports}, nil
}

func sandboxToProto(sb agent.Sandbox) *agentv1.Sandbox {
	return &agentv1.Sandbox{Spec: sandboxSpecToProto(sb.Spec), Ip: sb.IP.String()}
}

// sandboxFromProto は、m を agent.Sandbox に戻す。IP が読めなければエラーを返す。
func sandboxFromProto(m *agentv1.Sandbox) (agent.Sandbox, error) {
	spec, err := sandboxSpecFromProto(m.GetSpec())
	if err != nil {
		return agent.Sandbox{}, err
	}
	ip, err := netip.ParseAddr(m.GetIp())
	if err != nil {
		return agent.Sandbox{}, fmt.Errorf("sandbox %s: bad IP %q: %w", spec.UID, m.GetIp(), err)
	}
	return agent.Sandbox{Spec: spec, IP: ip}, nil
}
