package builtin

import (
	"slices"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// etcdPrefix は、kube-apiserver が etcd に置くキーの頭（--etcd-prefix の既定）。
const etcdPrefix = "/registry/"

// Objects は、組み込みの観測する箇所が取り出す値から、イベントが指すオブジェクトを返す port.ObjectIdentifier
// （docs/decisions/0016-trace-filtering.md）。
type Objects struct{}

var _ port.ObjectIdentifier = Objects{}

// Objects は port.ObjectIdentifier を満たす。次の値を読む。
//
//   - namespace、name、uid、ownerUID: 1つのオブジェクトにまとめる。
//   - key: etcd のキー（/registry/ で始まる）なら、最後の2つの区切りを名前空間と名前に、区切りが2つ
//     （/registry/<種類>/<名前>）なら名前だけにする。それ以外は workqueue のキー（`名前空間/名前` か `名前`）とみなす。
func (Objects) Objects(e domain.Event) []domain.ObjectRef {
	if e.Lost > 0 {
		return nil
	}
	var out []domain.ObjectRef
	own := domain.ObjectRef{
		Namespace: e.Extracted[FieldNamespace],
		Name:      e.Extracted[FieldName],
		UID:       e.Extracted[FieldUID],
		OwnerUID:  e.Extracted[FieldOwnerUID],
	}
	if own != (domain.ObjectRef{}) {
		out = append(out, own)
	}
	if ref, ok := objectOfKey(e.Extracted[FieldKey]); ok && !slices.ContainsFunc(out, func(r domain.ObjectRef) bool { return r.Namespace == ref.Namespace && r.Name == ref.Name }) {
		out = append(out, ref)
	}
	return out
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
