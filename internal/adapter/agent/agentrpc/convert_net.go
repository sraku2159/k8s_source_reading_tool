package agentrpc

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/traceproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	agentv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/agent/v1"
)

// netEventToProto は、接続の観測を変換する。domain.NetEvent.Validate を満たさないものは誤りにする（NetSession は
// 満たすものだけを流す決まりなので、ここに来るのは実装の誤り）。
func netEventToProto(e domain.NetEvent) (*agentv1.NetEvent, error) {
	if err := e.Validate(); err != nil {
		return nil, err
	}
	if e.Access != nil {
		return &agentv1.NetEvent{Kind: &agentv1.NetEvent_Access{Access: &agentv1.NetAccess{
			Component: string(e.Access.Component),
			Time:      commonproto.TimeToProto(e.Access.Time),
			Flow:      traceproto.FlowFactsToProto(e.Access.Flow),
		}}}, nil
	}
	return &agentv1.NetEvent{Kind: &agentv1.NetEvent_Lost{Lost: &agentv1.NetLost{
		Component: string(e.Lost.Component),
		Time:      commonproto.TimeToProto(e.Lost.Time),
		Count:     int64(e.Lost.Count),
	}}}, nil
}

// netEventFromProto は netEventToProto の逆。どちらも持たないメッセージ（知らない種類を含む）は誤りにする。
func netEventFromProto(p *agentv1.NetEvent) (domain.NetEvent, error) {
	switch k := p.GetKind().(type) {
	case *agentv1.NetEvent_Access:
		a := k.Access
		return domain.NetEvent{Access: &domain.Access{
			Component: domain.ComponentName(a.GetComponent()),
			Time:      commonproto.TimeFromProto(a.GetTime()),
			Flow:      traceproto.FlowFactsFromProto(a.GetFlow()),
		}}, nil
	case *agentv1.NetEvent_Lost:
		l := k.Lost
		return domain.NetEvent{Lost: &domain.LostEvents{
			Component: domain.ComponentName(l.GetComponent()),
			Time:      commonproto.TimeFromProto(l.GetTime()),
			Count:     int(l.GetCount()),
		}}, nil
	}
	return domain.NetEvent{}, errUnknownMessage
}
