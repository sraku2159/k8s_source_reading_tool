package builtin_test

import (
	"slices"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/correlationrule/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// accessTo は、時刻 sec に Service 10.96.0.100:80 から Pod の IP podIP:8080 に届いたアクセス。
func accessTo(sec int, podIP string) domain.Observation {
	return domain.ObservedAccess(domain.Access{Component: kubeProxy, Time: time.Unix(int64(sec), 0), Flow: domain.FlowFacts{
		Protocol: domain.FlowTCP, Hook: domain.FlowPrerouting,
		Original: domain.FlowTuple{SrcIP: "10.244.0.5", SrcPort: 40000, DstIP: "10.96.0.100", DstPort: 80},
		Reply:    domain.FlowTuple{SrcIP: podIP, SrcPort: 8080, DstIP: "10.244.0.5", DstPort: 40000},
	}})
}

func podStatusAt(sec int, ns, name, ip string) domain.Observation {
	return domain.ObservedEvent(domain.Event{Probe: builtin.ProbeAPIServerPodStatus, Component: apiserver, Time: time.Unix(int64(sec), 0),
		Extracted: map[string]string{"podIP": ip, "namespace": ns, "name": name}})
}

func podDeleteAt(sec int, key, succeeded string) domain.Observation {
	return domain.ObservedEvent(domain.Event{Probe: builtin.ProbeAPIServerEtcdDelete, Component: apiserver, Time: time.Unix(int64(sec), 0),
		Extracted: map[string]string{"key": key, "succeeded": succeeded}})
}

// selected は、obs のすべての組を Link で判定し、Select が残した組を返す（usecase の関連付けと同じ順）。
func selected(obs []domain.Observation) [][2]int {
	r := builtin.PodEndpointRule()
	var links []domain.ObservationLink
	for a := range obs {
		for b := range obs {
			if basis, ok := r.Link(obs[a], obs[b]); a != b && ok {
				links = append(links, domain.ObservationLink{From: a, To: b, Basis: basis})
			}
		}
	}
	var out [][2]int
	for _, l := range r.Select(obs, links) {
		out = append(out, [2]int{l.From, l.To})
	}
	return out
}

// Pod の IP の使い回しで取り違えない決まり。
func TestPodEndpointDoesNotMixUpReusedIPs(t *testing.T) {
	const ip = "10.244.0.9"
	cases := map[string]struct {
		obs  []domain.Observation
		want [][2]int
	}{
		"the access goes to the pod that had the IP at that time": {
			obs:  []domain.Observation{podStatusAt(1, "default", "web-a", ip), accessTo(2, ip), podStatusAt(3, "default", "web-b", ip), accessTo(4, ip)},
			want: [][2]int{{0, 1}, {2, 3}},
		},
		"no link after the pod was deleted and before the next pod got the IP": {
			obs:  []domain.Observation{podStatusAt(1, "default", "web-a", ip), podDeleteAt(2, "/registry/pods/default/web-a", "true"), accessTo(3, ip)},
			want: nil,
		},
		"a failed delete does not cut the link": {
			obs:  []domain.Observation{podStatusAt(1, "default", "web-a", ip), podDeleteAt(2, "/registry/pods/default/web-a", "false"), accessTo(3, ip)},
			want: [][2]int{{0, 2}},
		},
		"a delete of another pod does not cut the link": {
			obs:  []domain.Observation{podStatusAt(1, "default", "web-a", ip), podDeleteAt(2, "/registry/pods/other/web-a", "true"), accessTo(3, ip)},
			want: [][2]int{{0, 2}},
		},
		"a delete after the access does not cut the link": {
			obs:  []domain.Observation{podStatusAt(1, "default", "web-a", ip), accessTo(2, ip), podDeleteAt(3, "/registry/pods/default/web-a", "true")},
			want: [][2]int{{0, 1}},
		},
		"a pod recreated with the same name after the delete": {
			obs: []domain.Observation{
				podStatusAt(1, "default", "web-a", ip), podDeleteAt(2, "/registry/pods/default/web-a", "true"),
				podStatusAt(3, "default", "web-a", ip), accessTo(4, ip),
			},
			want: [][2]int{{2, 3}},
		},
		// 時刻が同じなら、並び（観測した順）で前後を決める。
		"a delete at the same time, between the update and the access, cuts the link": {
			obs:  []domain.Observation{podStatusAt(1, "default", "web-a", ip), podDeleteAt(1, "/registry/pods/default/web-a", "true"), accessTo(1, ip)},
			want: nil,
		},
		"a delete at the same time, before the update, does not cut the link": {
			obs:  []domain.Observation{podDeleteAt(1, "/registry/pods/default/web-a", "true"), podStatusAt(1, "default", "web-a", ip), accessTo(1, ip)},
			want: [][2]int{{1, 2}},
		},
		"a delete at the same time, after the access, does not cut the link": {
			obs:  []domain.Observation{podStatusAt(1, "default", "web-a", ip), accessTo(1, ip), podDeleteAt(1, "/registry/pods/default/web-a", "true")},
			want: [][2]int{{0, 1}},
		},
		"a delete cuts only the link of the deleted pod's update": {
			obs: []domain.Observation{
				podStatusAt(1, "default", "web-a", ip), podStatusAt(2, "default", "web-b", "10.244.0.8"),
				podDeleteAt(3, "/registry/pods/default/web-a", "true"), accessTo(4, ip), accessTo(4, "10.244.0.8"),
			},
			want: [][2]int{{1, 4}},
		},
		"another IP is never linked": {
			obs:  []domain.Observation{podStatusAt(1, "default", "web-a", "10.244.0.8"), accessTo(2, ip)},
			want: nil,
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := selected(c.obs); !slices.Equal(got, c.want) {
				t.Errorf("selected = %v, want %v", got, c.want)
			}
		})
	}
}

// IPv4 を IPv6 に埋め込んだ形の Pod の IP も、アクセスの IPv4 とそろえる。読めない IP からはキーを作らない。
func TestPodEndpointKeys(t *testing.T) {
	r := builtin.PodEndpointRule()
	want := []domain.CorrelationKey{{Kind: builtin.KeyPodIP, Value: "10.244.0.9"}}
	for name, o := range map[string]domain.Observation{
		"pod status":         podStatusAt(1, "default", "web-a", "10.244.0.9"),
		"pod status, mapped": podStatusAt(1, "default", "web-a", "::ffff:10.244.0.9"),
		"access":             accessTo(2, "10.244.0.9"),
	} {
		if got := r.Keys(o); !slices.Equal(got, want) {
			t.Errorf("%s: Keys = %v, want %v", name, got, want)
		}
	}
	for name, o := range map[string]domain.Observation{
		"unreadable IP": podStatusAt(1, "default", "web-a", ""),
		"delete":        podDeleteAt(1, "/registry/pods/default/web-a", "true"),
	} {
		if got := r.Keys(o); len(got) != 0 {
			t.Errorf("%s: Keys = %v, want none", name, got)
		}
	}
}
