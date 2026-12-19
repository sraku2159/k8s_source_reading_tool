package agentrpc

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	agentv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/agent/v1"
)

func TestNetEventRoundTrip(t *testing.T) {
	at := time.Date(2026, 12, 19, 1, 2, 3, 4, time.UTC)
	for _, e := range []domain.NetEvent{
		{Access: &domain.Access{Component: "kube-proxy-0", Time: at, Flow: domain.FlowFacts{
			Protocol: domain.FlowUDP,
			Hook:     domain.FlowLocalOut,
			Original: domain.FlowTuple{SrcIP: "10.244.0.5", SrcPort: 53000, DstIP: "10.96.0.10", DstPort: 53},
			Reply:    domain.FlowTuple{SrcIP: "10.244.0.3", SrcPort: 53, DstIP: "10.244.0.5", DstPort: 53000},
		}}},
		{Lost: &domain.LostEvents{Component: "kube-proxy-0", Time: at, Count: 3}},
	} {
		p, err := netEventToProto(e)
		if err != nil {
			t.Fatalf("netEventToProto(%+v): %v", e, err)
		}
		got, err := netEventFromProto(p)
		if err != nil {
			t.Fatalf("netEventFromProto: %v", err)
		}
		if !reflect.DeepEqual(got, e) {
			t.Errorf("round trip: got %+v, want %+v", got, e)
		}
	}
}

func TestNetEventToProtoRejectsInvalid(t *testing.T) {
	if _, err := netEventToProto(domain.NetEvent{}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("empty event: %v, want ErrInvalidArgument", err)
	}
}

func TestNetEventFromProtoRejectsEmpty(t *testing.T) {
	if _, err := netEventFromProto(&agentv1.NetEvent{}); err == nil {
		t.Error("an event with neither access nor lost must be an error")
	}
}
