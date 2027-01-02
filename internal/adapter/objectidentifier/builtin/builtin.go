// Package builtin は port.ObjectIdentifier の組み込みの実装。組み込みの観測する箇所が取り出す値
// （internal/adapter/extracted）から、イベントが指すオブジェクトを読む。
package builtin

import (
	"slices"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/extracted"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録名。
const Name = "builtin"

// etcdPrefix は、kube-apiserver が etcd に置くキーの頭（--etcd-prefix のデフォルト）。
const etcdPrefix = "/registry/"

// Identifier は、組み込みの観測する箇所が取り出す値から、イベントが指すオブジェクトを返す port.ObjectIdentifier
// （docs/decisions/0016-trace-filtering.md）。
type Identifier struct{}

var _ port.ObjectIdentifier = Identifier{}

// Objects は port.ObjectIdentifier を満たす。次の値を読む。
//
//   - namespace、name、uid、ownerUID: 1つのオブジェクトにまとめる。Event を書く要求（resource が events）では読まない。
//     ReplicaSet や Pod の Event の名前は対象の名前で始まるので、読むと、kube-apiserver が Event の要求を処理するステップが
//     「関連付けられなかった処理」に入るため。
//   - key: etcd のキー（/registry/ で始まる）なら、最後の2つの区切りを名前空間と名前に、区切りが2つ
//     （/registry/<種類>/<名前>）なら名前だけにする。それ以外は workqueue のキー（`名前空間/名前` か `名前`）とみなす。
//   - servicePort: kube-proxy が書いたルールの Service。種類も分かっているので Resource を埋め、同じ名前の Deployment などと
//     同じものとみなされないようにする（名前だけでは Service と関係させない。0016 の 2026-12-19 の追記）。
func (Identifier) Objects(e domain.Event) []domain.ObjectRef {
	var out []domain.ObjectRef
	own := domain.ObjectRef{
		Namespace: e.Extracted[extracted.Namespace],
		Name:      e.Extracted[extracted.Name],
		UID:       e.Extracted[extracted.UID],
		OwnerUID:  e.Extracted[extracted.OwnerUID],
	}
	if own != (domain.ObjectRef{}) && e.Extracted[extracted.Resource] != eventsResource {
		out = append(out, own)
	}
	if ref, ok := objectOfKey(e.Extracted[extracted.Key]); ok && !slices.ContainsFunc(out, func(r domain.ObjectRef) bool { return r.Namespace == ref.Namespace && r.Name == ref.Name }) {
		out = append(out, ref)
	}
	if ref, ok := serviceOfPort(e.Extracted[extracted.ServicePort]); ok {
		out = append(out, ref)
	}
	return out
}

// eventsResource は Event のリソースの名前。
const eventsResource = "events"

// serviceResource は、Service を etcd に置くキーの、種類の部分。
const serviceResource = "services/specs"

// serviceOfPort は、kube-proxy の Service のポートの名前（`名前空間/名前:ポートの名前` か `名前空間/名前`。Kubernetes v1.38.0
// pkg/proxy/types.go の ServicePortName.String）が指す Service を返す。
func serviceOfPort(port string) (domain.ObjectRef, bool) {
	service, _, _ := strings.Cut(port, ":")
	ns, name, ok := strings.Cut(service, "/")
	if !ok || ns == "" || name == "" {
		return domain.ObjectRef{}, false
	}
	return domain.ObjectRef{Namespace: ns, Name: name, Resource: serviceResource}, true
}

// eventsPrefix は Event のキーの頭。core の Event と events.k8s.io の Event は同じところに置く。
const eventsPrefix = etcdPrefix + "events/"

// Created は port.ObjectIdentifier を満たす。etcd のキー（key）への書き込みで、比べた ModRevision
// （expectedRevision）が 0、つまりキーがまだなく、書き込みが成功した（succeeded が true）なら、キーが指す
// オブジェクトを作ったとみなす。
//
// kube-apiserver の etcd への書き込みは、どれも go.etcd.io/etcd/client/v3/kubernetes.Client.OptimisticPut で、
// キーの ModRevision が expectedRevision と等しいときだけ書く（etcd client/v3 v3.6.8 kubernetes/client.go:83-88）。
// ModRevision が 0 なのはキーがないときだけ。作成（store.Create）は 0 を渡し（kubernetes v1.36.0
// staging/src/k8s.io/apiserver/pkg/storage/etcd3/store.go:317）、更新（GuaranteedUpdate）は読んだオブジェクトの
// revision を渡す（同 :597）。オブジェクトがなく、更新で作るとき（apply など）は、読んだ revision が 0 のまま
// （同 :1020-1028）なので、これも作成になる。
//
// Event（/registry/events/）の作成は返さない。Event は、コンポーネントが処理の結果として作る記録で、送信した
// データにはならない。記録の最初に作られたオブジェクトを起点にするとき（0016）、関係しない Event を起点にしないため。
//
// kube-apiserver が自分に要求して作ったもの（requester が apiserverUser）も返さない。Service を作る要求の途中で作る
// IPAddress のように、送信したデータより先に作られるものがある（kubernetes v1.38.0
// pkg/registry/core/service/ipallocator/ipallocator.go の createIPAddress）。要求したユーザーを観測していない記録では、
// requester が空なので見分けられず、作成とみなす。
//
// 返す値には、キーから分かる種類（Resource）も入れる。
func (Identifier) Created(e domain.Event) (domain.ObjectRef, bool) {
	if e.Extracted[extracted.ExpectedRevision] != "0" || e.Extracted[extracted.Succeeded] != "true" {
		return domain.ObjectRef{}, false
	}
	key := e.Extracted[extracted.Key]
	if !strings.HasPrefix(key, etcdPrefix) || strings.HasPrefix(key, eventsPrefix) || e.Extracted[extracted.Requester] == apiserverUser {
		return domain.ObjectRef{}, false
	}
	ref, ok := objectOfKey(key)
	if ok {
		ref.Resource = resourceOfKey(key, ref)
	}
	return ref, ok
}

// apiserverUser は、kube-apiserver が自分に要求するときのユーザーの名前（kubernetes v1.38.0
// staging/src/k8s.io/apiserver/pkg/authentication/user/user.go の APIServerUser）。
const apiserverUser = "system:apiserver"

// resourceOfKey は、オブジェクト ref を指す etcd のキー key の、種類の部分を返す（/registry/services/specs/default/web なら
// services/specs）。
func resourceOfKey(key string, ref domain.ObjectRef) string {
	suffix := "/" + ref.Name
	if ref.Namespace != "" {
		suffix = "/" + ref.Namespace + suffix
	}
	return strings.TrimSuffix(strings.TrimPrefix(key, etcdPrefix), suffix)
}

// objectOfKey は、etcd のキーか workqueue のキーが指すオブジェクトを返す。
func objectOfKey(key string) (domain.ObjectRef, bool) {
	if key == "" {
		return domain.ObjectRef{}, false
	}
	if rest, ok := strings.CutPrefix(key, etcdPrefix); ok {
		parts := strings.Split(strings.Trim(rest, "/"), "/")
		switch {
		case len(parts) >= 3:
			return domain.ObjectRef{Namespace: parts[len(parts)-2], Name: parts[len(parts)-1]}, true
		case len(parts) == 2 && parts[1] != "":
			return domain.ObjectRef{Name: parts[1]}, true
		default:
			return domain.ObjectRef{}, false
		}
	}
	if ns, name, ok := strings.Cut(key, "/"); ok {
		if name == "" || strings.Contains(name, "/") {
			return domain.ObjectRef{}, false
		}
		return domain.ObjectRef{Namespace: ns, Name: name}, true
	}
	return domain.ObjectRef{Name: key}, true
}
