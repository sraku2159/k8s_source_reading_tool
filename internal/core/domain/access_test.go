package domain_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func validFlow() domain.FlowFacts {
	return domain.FlowFacts{
		Protocol: domain.FlowTCP,
		Hook:     domain.FlowLocalOut,
		Original: domain.FlowTuple{SrcIP: "172.18.0.2", SrcPort: 51000, DstIP: "10.96.0.100", DstPort: 80},
		Reply:    domain.FlowTuple{SrcIP: "10.244.0.7", SrcPort: 8080, DstIP: "172.18.0.2", DstPort: 51000},
	}
}

func TestFlowFactsValidate(t *testing.T) {
	if err := validFlow().Validate(); err != nil {
		t.Fatalf("valid flow: %v", err)
	}
	for name, change := range map[string]func(*domain.FlowFacts){
		"unknown protocol": func(f *domain.FlowFacts) { f.Protocol = "icmp" },
		"unknown hook":     func(f *domain.FlowFacts) { f.Hook = "forward" },
		"bad original ip":  func(f *domain.FlowFacts) { f.Original.DstIP = "web" },
		"zero reply port":  func(f *domain.FlowFacts) { f.Reply.SrcPort = 0 },
		"too large port":   func(f *domain.FlowFacts) { f.Original.SrcPort = 65536 },
	} {
		t.Run(name, func(t *testing.T) {
			f := validFlow()
			change(&f)
			if err := f.Validate(); !errors.Is(err, domain.ErrInvalidArgument) {
				t.Errorf("Validate = %v, want ErrInvalidArgument", err)
			}
			if keys := f.Keys(); keys != nil {
				t.Errorf("Keys = %v, want none for an invalid flow", keys)
			}
		})
	}
}

func TestFlowFactsKeys(t *testing.T) {
	want := []domain.CorrelationKey{
		{Kind: domain.KeyServicePort, Value: "tcp/10.96.0.100:80"},
		{Kind: domain.KeyEndpoint, Value: "tcp/10.244.0.7:8080"},
	}
	if got := validFlow().Keys(); !slices.Equal(got, want) {
		t.Errorf("Keys = %v, want %v", got, want)
	}

	v6 := validFlow()
	v6.Protocol = domain.FlowUDP
	v6.Original.DstIP, v6.Reply.SrcIP = "fd00:10:96::a", "fd00:10:244::7"
	want6 := []domain.CorrelationKey{
		{Kind: domain.KeyServicePort, Value: "udp/[fd00:10:96::a]:80"},
		{Kind: domain.KeyEndpoint, Value: "udp/[fd00:10:244::7]:8080"},
	}
	if got := v6.Keys(); !slices.Equal(got, want6) {
		t.Errorf("IPv6 Keys = %v, want %v", got, want6)
	}
}

func TestNetEventValidate(t *testing.T) {
	access := &domain.Access{Component: "kube-proxy-0", Flow: validFlow()}
	lost := &domain.LostEvents{Component: "kube-proxy-0", Count: 3}
	for name, tc := range map[string]struct {
		e  domain.NetEvent
		ok bool
	}{
		"access":         {domain.NetEvent{Access: access}, true},
		"lost":           {domain.NetEvent{Lost: lost}, true},
		"neither":        {domain.NetEvent{}, false},
		"both":           {domain.NetEvent{Access: access, Lost: lost}, false},
		"zero lost":      {domain.NetEvent{Lost: &domain.LostEvents{}}, false},
		"invalid access": {domain.NetEvent{Access: &domain.Access{}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			err := tc.e.Validate()
			if tc.ok && err != nil {
				t.Errorf("Validate = %v, want nil", err)
			}
			if !tc.ok && !errors.Is(err, domain.ErrInvalidArgument) {
				t.Errorf("Validate = %v, want ErrInvalidArgument", err)
			}
		})
	}
}

func TestTraceValidateWithAccesses(t *testing.T) {
	steps := []domain.Step{{ID: "s1", Component: "kube-proxy"}}
	access := domain.TraceAccess{ID: "a1", Access: domain.Access{Component: "kube-proxy-0", Flow: validFlow()}}
	ok := domain.Trace{
		Steps:    steps,
		Accesses: []domain.TraceAccess{access},
		Result: &domain.TraceResult{
			Links: []domain.Link{{From: "a1", To: "s1", Rule: "service-access", Basis: validFlow().Keys()[:1]}},
		},
	}
	if err := ok.Validate(); err != nil {
		t.Errorf("a link from an access to a step: %v", err)
	}

	dup := ok
	dup.Accesses = []domain.TraceAccess{{ID: "s1", Access: access.Access}}
	dup.Result = &domain.TraceResult{}
	if err := dup.Validate(); err == nil {
		t.Error("an access with the ID of a step must be invalid")
	}

	unknown := ok
	unknown.Accesses = nil
	if err := unknown.Validate(); err == nil {
		t.Error("a link from an unknown access must be invalid")
	}
}
