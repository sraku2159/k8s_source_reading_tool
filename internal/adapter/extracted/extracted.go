// Package extracted は、組み込みの観測する箇所が取り出す値の名前（domain.Extraction.Name、domain.Event.Extracted のキー）を
// 決める。値を読む側（関連付けのルールの correlationrule/builtin、オブジェクトを読む objectidentifier/builtin）が共有する。
// 観測する箇所の定義（probecatalog/builtin の probes.yaml）と組み込みのルールの定義（correlationrule/builtin の rules.yaml）は、
// 同じ名前を文字列で書く。
package extracted

const (
	Key       = "key" // etcd のキー、または workqueue のキー（観測する箇所で意味が決まる）
	Succeeded = "succeeded"
	// ExpectedRevision は、kube-apiserver が etcd に書くときに比べる、キーの今の ModRevision。0 はキーが
	// まだないこと（OptimisticPut、#624）。
	ExpectedRevision = "expectedRevision"
	UID              = "uid"
	Namespace        = "namespace"
	Name             = "name"
	OwnerUID         = "ownerUID"
	// Requester は、kube-apiserver に作成を要求したユーザーの名前。
	Requester = "requester"
	// Resource は kube-apiserver の要求が扱うリソース（deployments など）。
	Resource = "resource"
	// ServicePort は、kube-proxy が書いたルールの Service のポート（namespace/name:port、ポートに名前がなければ
	// namespace/name）。
	ServicePort = "servicePort"
)
