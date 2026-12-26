package builtin

import (
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// ServiceAccessRuleName は、Service へのアクセスを、転送のルールを書いた kube-proxy の処理につなぐルールの名前
// （docs/decisions/0030-service-access-events.md）。
const ServiceAccessRuleName = "service-access"

// kube-proxy の、Service の転送のルールを書く関数の観測する箇所。kube-proxy のモード（--proxy-mode）ごとに1つずつ
// ある。動くのは選んだモードの関数だけなので、ルールはどちらも同じに扱う（組み込みの観測する箇所の定義と同じ ID）。
const (
	ProbeKubeProxyIPTablesEndpointRules domain.ProbeID = "kube-proxy-iptables-endpoint-rules" // iptables の writeServiceToEndpointRules
	ProbeKubeProxyNFTablesEndpointDNATs domain.ProbeID = "kube-proxy-nftables-endpoint-dnats" // nftables の writeServiceToEndpointDNATs
)

// kube-proxy の書き込みの観測する箇所から取り出す値の名前。ClusterIP は net.IP のバイト列で、式では文字列の表記に
// できないので、長さと IPv4 の4バイトを数で取り出す（4バイトの形なら添字 0〜3、16バイトの形なら 12〜15）。
const (
	FieldClusterIPLen = "clusterIPLen"
	// FieldClusterIP10 と FieldClusterIP11 は、16バイトの形の ClusterIP の 10 と 11 の添字のバイト。IPv4 を埋め込んだ形
	// （::ffff:a.b.c.d）なら 255。
	FieldClusterIP10 = "clusterIP10"
	FieldClusterIP11 = "clusterIP11"
	FieldPort        = "port"
	FieldProtocol    = "protocol" // v1.Protocol（"TCP"、"UDP"、"SCTP"）
)

// clusterIPFields は、ClusterIP の形（バイト列の長さ）ごとの、IPv4 の4バイトを取り出した値の名前。
var clusterIPFields = map[int][4]string{
	4:  {"clusterIP0", "clusterIP1", "clusterIP2", "clusterIP3"},
	16: {"clusterIP12", "clusterIP13", "clusterIP14", "clusterIP15"},
}

// serviceAccess は、Service へのアクセスを、アクセスより前でいちばん近い、同じ Service のポート（ClusterIP:port と
// プロトコル）の転送のルールを書いた kube-proxy の処理につなぐルール。キーは domain.KeyServicePort で、アクセスの側は
// domain.FlowFacts.Keys の元の宛先、書き込みの側は取り出した ClusterIP と port から作る。値はどちらも
// 「プロトコル/IP:port」（例: tcp/10.96.0.100:80）。
//
// kube-proxy は Service や EndpointSlice が変わるたびにルールを書き直すので、アクセスを転送したのは、その前の最後の
// 書き込みのルール。届いた Pod（endpoint）は書き込みの引数のスライスにあり、式では全部を読めないので、つなぐのは
// Service のポートまでにする。IPv4 だけを扱う（接続の観測も IPv4 だけ）。
type serviceAccess struct{}

// ServiceAccessRule は、Service へのアクセスと kube-proxy の書き込みをつなぐルールを返す。
func ServiceAccessRule() port.CorrelationRule { return serviceAccess{} }

func (serviceAccess) Name() string { return ServiceAccessRuleName }

func (serviceAccess) Keys(o domain.Observation) []domain.CorrelationKey {
	switch {
	case o.Access != nil:
		return servicePortKeys(o.Access.Flow.Keys())
	case o.Event != nil:
		if k, ok := writeKey(*o.Event); ok {
			return []domain.CorrelationKey{k}
		}
	}
	return nil
}

// Link は、from が kube-proxy の書き込み、to がアクセスで、書き込みがアクセスより後でなく、キーが同じなら結ぶ。
func (r serviceAccess) Link(from, to domain.Observation) ([]domain.CorrelationKey, bool) {
	if from.Event == nil || to.Access == nil || from.Time().After(to.Time()) {
		return nil, false
	}
	w, ok := writeKey(*from.Event)
	if !ok || !slices.Contains(r.Keys(to), w) {
		return nil, false
	}
	return []domain.CorrelationKey{w}, true
}

func (serviceAccess) Merges([]domain.Observation) []domain.ObservationGroup { return nil }

// Select は、アクセスごとに、前でいちばん近い書き込みへの関連付けだけを残す。時刻が同じなら、並びで後の書き込みを採る。
func (serviceAccess) Select(obs []domain.Observation, links []domain.ObservationLink) []domain.ObservationLink {
	later := func(x, y int) bool { // 書き込み x が y より後か
		tx, ty := obs[x].Time(), obs[y].Time()
		if !tx.Equal(ty) {
			return tx.After(ty)
		}
		return x > y
	}
	best := map[int]int{} // アクセスの添字から、links の添字
	for i, l := range links {
		if j, ok := best[l.To]; !ok || later(l.From, links[j].From) {
			best[l.To] = i
		}
	}
	out := make([]domain.ObservationLink, 0, len(best))
	for i, l := range links {
		if best[l.To] == i {
			out = append(out, l)
		}
	}
	return out
}

// servicePortKeys は、キーのうち Service のポートのキーだけを返す。
func servicePortKeys(keys []domain.CorrelationKey) []domain.CorrelationKey {
	return slices.DeleteFunc(keys, func(k domain.CorrelationKey) bool { return k.Kind != domain.KeyServicePort })
}

// writeKey は、kube-proxy の書き込みのイベントから、Service のポートのキーを作る。ほかの観測する箇所のイベント、
// 読めない値のあるイベント、IPv4 でない ClusterIP では作らない。
func writeKey(e domain.Event) (domain.CorrelationKey, bool) {
	if e.Probe != ProbeKubeProxyIPTablesEndpointRules && e.Probe != ProbeKubeProxyNFTablesEndpointDNATs {
		return domain.CorrelationKey{}, false
	}
	ip, ok := clusterIPv4(e.Extracted)
	if !ok {
		return domain.CorrelationKey{}, false
	}
	port, err := strconv.ParseUint(e.Extracted[FieldPort], 10, 16)
	protocol := strings.ToLower(e.Extracted[FieldProtocol])
	if err != nil || port == 0 || protocol == "" {
		return domain.CorrelationKey{}, false
	}
	value := protocol + "/" + netip.AddrPortFrom(ip, uint16(port)).String()
	return domain.CorrelationKey{Kind: domain.KeyServicePort, Value: value}, true
}

// clusterIPv4 は、取り出した ClusterIP の長さと4バイトから IPv4 のアドレスを作る。16バイトの形は、IPv4 を IPv6 に
// 埋め込んだ形（::ffff:a.b.c.d）のときだけ IPv4 とみなし、その目印になる 10 と 11 の添字のバイトが 255 かで見分ける（先頭の
// 10バイトは取り出す式の数に収まらないので見ない）。
func clusterIPv4(x map[string]string) (netip.Addr, bool) {
	n, err := strconv.Atoi(x[FieldClusterIPLen])
	if err != nil {
		return netip.Addr{}, false
	}
	names, ok := clusterIPFields[n]
	if !ok {
		return netip.Addr{}, false
	}
	if n == 16 && (x[FieldClusterIP10] != "255" || x[FieldClusterIP11] != "255") {
		return netip.Addr{}, false
	}
	var b [4]byte
	for i, name := range names {
		v, err := strconv.ParseUint(x[name], 10, 8)
		if err != nil {
			return netip.Addr{}, false
		}
		b[i] = byte(v)
	}
	return netip.AddrFrom4(b), true
}
