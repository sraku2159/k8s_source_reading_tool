// Package builtin は port.ObjectIdentifier の組み込みの実装。組み込みの観測する箇所と相関のルール
// （internal/adapter/correlationrule/builtin）が取り出す値から、イベントが指すオブジェクトを読む。
package builtin

import (
	"slices"
	"strings"

	rules "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/correlationrule/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録名。
const Name = "builtin"

// etcdPrefix は、kube-apiserver が etcd に置くキーの頭（--etcd-prefix の既定）。
const etcdPrefix = "/registry/"

// Identifier は、組み込みの観測する箇所が取り出す値から、イベントが指すオブジェクトを返す port.ObjectIdentifier
// （docs/decisions/0016-trace-filtering.md）。
type Identifier struct{}

var _ port.ObjectIdentifier = Identifier{}

// Objects は port.ObjectIdentifier を満たす。次の値を読む。
//
//   - namespace、name、uid、ownerUID: 1つのオブジェクトにまとめる。
//   - key: etcd のキー（/registry/ で始まる）なら、最後の2つの区切りを名前空間と名前に、区切りが2つ
//     （/registry/<種類>/<名前>）なら名前だけにする。それ以外は workqueue のキー（`名前空間/名前` か `名前`）とみなす。
func (Identifier) Objects(e domain.Event) []domain.ObjectRef {
	if e.Lost > 0 {
		return nil
	}
	var out []domain.ObjectRef
	own := domain.ObjectRef{
		Namespace: e.Extracted[rules.FieldNamespace],
		Name:      e.Extracted[rules.FieldName],
		UID:       e.Extracted[rules.FieldUID],
		OwnerUID:  e.Extracted[rules.FieldOwnerUID],
	}
	if own != (domain.ObjectRef{}) {
		out = append(out, own)
	}
	if ref, ok := objectOfKey(e.Extracted[rules.FieldKey]); ok && !slices.ContainsFunc(out, func(r domain.ObjectRef) bool { return r.Namespace == ref.Namespace && r.Name == ref.Name }) {
		out = append(out, ref)
	}
	return out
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
func (Identifier) Created(e domain.Event) (domain.ObjectRef, bool) {
	if e.Lost > 0 || e.Extracted[rules.FieldExpectedRevision] != "0" || e.Extracted[rules.FieldSucceeded] != "true" {
		return domain.ObjectRef{}, false
	}
	key := e.Extracted[rules.FieldKey]
	if !strings.HasPrefix(key, etcdPrefix) || strings.HasPrefix(key, eventsPrefix) {
		return domain.ObjectRef{}, false
	}
	return objectOfKey(key)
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
