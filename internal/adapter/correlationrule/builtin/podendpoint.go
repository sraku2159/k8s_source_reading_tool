package builtin

import (
	"net/netip"
	"slices"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/extracted"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// PodEndpointRuleName は、Service へのアクセスを、届いた先の Pod の status の更新につなぐルールの名前
// （docs/decisions/0030-service-access-events.md）。
const PodEndpointRuleName = "pod-endpoint"

// KeyPodIP は、Pod の IP を表すキーの種類。値は IP の表記（例: 10.244.0.9）。アクセスの届いた先（返事の向きの送り元）
// には port があるが、Pod の status には IP しかないので、IP だけで比べる。中心のパッケージの種類の定数にはないので、
// ここで決める。
const KeyPodIP domain.CorrelationKeyKind = "pod-ip"

// 観測する箇所の ID（組み込みの観測する箇所の定義と同じ）。
const (
	ProbeAPIServerPodStatus  domain.ProbeID = "apiserver-pod-status"  // podStatusStrategy.PrepareForUpdate の入口
	ProbeAPIServerEtcdDelete domain.ProbeID = "apiserver-etcd-delete" // OptimisticDelete の戻り
)

// FieldPodIP は、Pod の status の更新から取り出す、Pod の IP（status.podIPs の最初のもの）の名前。
const FieldPodIP = "podIP"

// podKeyPrefix は、kube-apiserver が Pod を置く etcd のキーの頭（--etcd-prefix のデフォルトの /registry）。
const podKeyPrefix = "/registry/pods/"

// podEndpoint は、Service へのアクセスを、届いた先の IP を持つ Pod の status の更新のうち、アクセスより前でいちばん
// 近いものにつなぐルール。Pod の status の更新は Pod（名前、uid、所有者）を指すので、絞り込み（0016）はこの関連付けで、
// 関係する Pod に届いたアクセスを関係するものにする。
//
// Pod の IP は、Pod が消えたあと別の Pod に使い回されうる。取り違えないよう、次の決まりで絞る（Select）。
//   - 同じ IP の更新が2つ以上あれば、アクセスより前でいちばん近いもの（その時点でその IP を持っていた Pod）だけにつなぐ。
//   - その Pod の削除（etcd のキー /registry/pods/<namespace>/<name> の削除の成功）を、更新のあと、アクセスより前に
//     観測したら、つながない（消えた Pod には届かない。届いたのは、まだ status を観測していない別の Pod）。
//
// 名前が同じ Pod を消して作り直したときは、作り直した Pod の更新が削除より後に来るので、そちらにつながる。
type podEndpoint struct{}

// PodEndpointRule は、Service へのアクセスと Pod の status の更新をつなぐルールを返す。
func PodEndpointRule() port.CorrelationRule { return podEndpoint{} }

func (podEndpoint) Name() string { return PodEndpointRuleName }

func (podEndpoint) Keys(o domain.Observation) []domain.CorrelationKey {
	if ip, ok := podIPOf(o); ok {
		return []domain.CorrelationKey{{Kind: KeyPodIP, Value: ip.String()}}
	}
	return nil
}

// Link は、from が Pod の status の更新、to がアクセスで、更新がアクセスより後でなく、IP が同じなら結ぶ。
func (r podEndpoint) Link(from, to domain.Observation) ([]domain.CorrelationKey, bool) {
	if from.Event == nil || to.Access == nil || from.Time().After(to.Time()) {
		return nil, false
	}
	a, ok1 := podIPOf(from)
	b, ok2 := podIPOf(to)
	if !ok1 || !ok2 || a != b {
		return nil, false
	}
	return []domain.CorrelationKey{{Kind: KeyPodIP, Value: a.String()}}, true
}

func (podEndpoint) Merges([]domain.Observation) []domain.ObservationGroup { return nil }

// Select は、アクセスごとに、前でいちばん近い更新への関連付けだけを残し、その Pod の削除を更新とアクセスのあいだに
// 観測していれば、それも外す。時刻が同じなら、並びで後の更新を採り、削除は更新より後でアクセスより前の並びにある
// ものだけを数える。
func (podEndpoint) Select(obs []domain.Observation, links []domain.ObservationLink) []domain.ObservationLink {
	later := func(x, y int) bool { // x が y より後か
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
	var deletions []int // Pod の削除に成功したイベントの添字
	for i, o := range obs {
		if o.Event != nil && podDeletion(*o.Event) {
			deletions = append(deletions, i)
		}
	}
	deleted := func(l domain.ObservationLink) bool {
		key, ok := podKey(*obs[l.From].Event)
		return ok && slices.ContainsFunc(deletions, func(d int) bool {
			return obs[d].Event.Extracted[extracted.Key] == key && later(d, l.From) && later(l.To, d)
		})
	}
	out := make([]domain.ObservationLink, 0, len(best))
	for i, l := range links {
		if best[l.To] == i && !deleted(l) {
			out = append(out, l)
		}
	}
	return out
}

// podIPOf は、Pod の status の更新なら Pod の IP を、アクセスなら届いた先（返事の向きの送り元）の IP を返す。
// IPv4 を IPv6 に埋め込んだ形は IPv4 にそろえる。
func podIPOf(o domain.Observation) (netip.Addr, bool) {
	var s string
	switch {
	case o.Access != nil:
		if o.Access.Flow.Validate() != nil {
			return netip.Addr{}, false
		}
		s = o.Access.Flow.Reply.SrcIP
	case o.Event != nil && o.Event.Probe == ProbeAPIServerPodStatus:
		s = o.Event.Extracted[FieldPodIP]
	default:
		return netip.Addr{}, false
	}
	ip, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Addr{}, false
	}
	return ip.Unmap(), true
}

// podKey は、Pod の status の更新が指す Pod の etcd のキーを返す。名前空間か名前が読めなければ false。
func podKey(e domain.Event) (string, bool) {
	ns, name := e.Extracted[extracted.Namespace], e.Extracted[extracted.Name]
	if ns == "" || name == "" {
		return "", false
	}
	return podKeyPrefix + ns + "/" + name, true
}

// podDeletion は、e が Pod の etcd のキーの削除に成功したイベントかを返す。
func podDeletion(e domain.Event) bool {
	return e.Probe == ProbeAPIServerEtcdDelete && strings.HasPrefix(e.Extracted[extracted.Key], podKeyPrefix) && e.Extracted[extracted.Succeeded] == "true"
}
