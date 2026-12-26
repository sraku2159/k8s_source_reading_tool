package builtin_test

import (
	"slices"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/correlationrule/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func kubeProxyWrite(p domain.ProbeID, kv ...string) domain.Observation {
	x := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		x[kv[i]] = kv[i+1]
	}
	return domain.ObservedEvent(domain.Event{Probe: p, Component: kubeProxy, Extracted: x, Time: time.Unix(1, 0)})
}

// 書き込みのキーは、ClusterIP の形（4バイトか、IPv4 を埋め込んだ16バイト）によらず「プロトコル/IP:port」にする。
func TestServiceAccessWriteKeys(t *testing.T) {
	r := builtin.ServiceAccessRule()
	want := []domain.CorrelationKey{{Kind: domain.KeyServicePort, Value: "tcp/10.96.0.100:80"}}
	cases := map[string]struct {
		probe domain.ProbeID
		kv    []string
		want  []domain.CorrelationKey
	}{
		"16 bytes, iptables": {builtin.ProbeKubeProxyIPTablesEndpointRules, []string{
			"clusterIPLen", "16", "clusterIP10", "255", "clusterIP11", "255",
			"clusterIP12", "10", "clusterIP13", "96", "clusterIP14", "0", "clusterIP15", "100", "port", "80", "protocol", "TCP",
		}, want},
		"4 bytes, nftables": {builtin.ProbeKubeProxyNFTablesEndpointDNATs, []string{
			"clusterIPLen", "4", "clusterIP0", "10", "clusterIP1", "96", "clusterIP2", "0", "clusterIP3", "100", "port", "80", "protocol", "TCP",
		}, want},
		"16 bytes that are not IPv4": {builtin.ProbeKubeProxyIPTablesEndpointRules, []string{
			"clusterIPLen", "16", "clusterIP10", "0", "clusterIP11", "0",
			"clusterIP12", "10", "clusterIP13", "96", "clusterIP14", "0", "clusterIP15", "100", "port", "80", "protocol", "TCP",
		}, nil},
		"unreadable byte": {builtin.ProbeKubeProxyNFTablesEndpointDNATs, []string{
			"clusterIPLen", "4", "clusterIP0", "10", "clusterIP1", "", "clusterIP2", "0", "clusterIP3", "100", "port", "80", "protocol", "TCP",
		}, nil},
		"no port": {builtin.ProbeKubeProxyNFTablesEndpointDNATs, []string{
			"clusterIPLen", "4", "clusterIP0", "10", "clusterIP1", "96", "clusterIP2", "0", "clusterIP3", "100", "protocol", "TCP",
		}, nil},
		"another probe": {builtin.ProbeKCMDeploymentSync, []string{
			"clusterIPLen", "4", "clusterIP0", "10", "clusterIP1", "96", "clusterIP2", "0", "clusterIP3", "100", "port", "80", "protocol", "TCP",
		}, nil},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := r.Keys(kubeProxyWrite(c.probe, c.kv...)); !slices.Equal(got, c.want) {
				t.Errorf("Keys = %v, want %v", got, c.want)
			}
		})
	}
}

// アクセスのキーは、元の宛先（Service のポート）だけ。届いた Pod（endpoint）のキーは使わない。
func TestServiceAccessAccessKeys(t *testing.T) {
	a := domain.ObservedAccess(domain.Access{Component: kubeProxy, Time: time.Unix(2, 0), Flow: domain.FlowFacts{
		Protocol: domain.FlowUDP, Hook: domain.FlowPrerouting,
		Original: domain.FlowTuple{SrcIP: "10.244.0.5", SrcPort: 40000, DstIP: "10.96.0.10", DstPort: 53},
		Reply:    domain.FlowTuple{SrcIP: "10.244.0.10", SrcPort: 53, DstIP: "10.244.0.5", DstPort: 40000},
	}})
	want := []domain.CorrelationKey{{Kind: domain.KeyServicePort, Value: "udp/10.96.0.10:53"}}
	if got := builtin.ServiceAccessRule().Keys(a); !slices.Equal(got, want) {
		t.Errorf("Keys = %v, want %v", got, want)
	}
}
