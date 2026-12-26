package domain

import "time"

// GroupVersionKind はオブジェクトの種類。
type GroupVersionKind struct {
	Group   string
	Version string
	Kind    string
}

// APIVersion は YAML の apiVersion に書く値を返す（core グループは version だけ）。
func (g GroupVersionKind) APIVersion() string {
	if g.Group == "" {
		return g.Version
	}
	return g.Group + "/" + g.Version
}

// FieldSchema はフィールドのツリー。フィールドの説明、フォームの選択肢、テンプレートの元にする。
type FieldSchema struct {
	Name        string
	Type        string
	Description string
	Enum        []string
	Default     string
	Required    bool
	Fields      []FieldSchema
	// Items は配列の要素のスキーマ。配列でなければ nil。
	Items *FieldSchema
}

// Operation は送信の操作。
type Operation string

const (
	// OperationCreate は作成。同じ名前のものがあれば ErrAlreadyExists。
	OperationCreate Operation = "create"
	// OperationUpdate は置き換え。なければ ErrNotFound。
	OperationUpdate Operation = "update"
	// OperationDelete は削除。なければ ErrNotFound。
	OperationDelete Operation = "delete"
	// OperationPatch は、Manifest を差分として今のオブジェクトに重ねる（kubectl patch）。なければ ErrNotFound。
	// 差分の形（strategic merge patch か merge patch か）は実装が決める。
	OperationPatch Operation = "patch"
	// OperationApply は、Manifest を望む状態として送る（kubectl apply）。なければ作成し、あれば重ねて更新する。
	// 同じものを何度送ってもエラーにならない。
	OperationApply Operation = "apply"
)

// Object は送信するオブジェクト。Manifest は YAML か JSON。OperationPatch では差分を入れる。
type Object struct {
	GVK       GroupVersionKind
	Namespace string
	Name      string
	Manifest  []byte
}

// SubmitResult は送信の結果。AuditID は追跡の関連付けに使う。
type SubmitResult struct {
	UID             string
	ResourceVersion string
	AuditID         string
}

// ObjectRef は、追跡のイベントが指す Kubernetes のオブジェクト。分かった項目だけを埋める（空は「分からない」）。
// トレースを送信したデータに関係する処理に絞るのに使う（docs/decisions/0016-trace-filtering.md）。
type ObjectRef struct {
	Namespace string
	Name      string
	UID       string
	// OwnerUID は、所有者（ownerReferences のうち controller のもの）の UID。Pod なら ReplicaSet の UID。
	OwnerUID string
	// Resource は、種類を表す etcd のキーの部分（/registry/ と名前空間のあいだ。例: Service なら services/specs）。
	// 名前だけでは、別の種類の同じ名前のオブジェクトと見分けられないイベント（kube-proxy の書き込みなど）で埋める。空でない
	// ものは、種類も同じと分かっているオブジェクトとだけ、名前で同じとみなす。
	Resource string
}

// ObjectChange は、オブジェクトの変更（作成、更新、削除）を受け取ったこと。追跡に頼らずに、送信した処理が
// 落ち着いた時刻を知るのに使う（追跡の負荷の計測、#396）。
type ObjectChange struct {
	// Object は変更されたオブジェクト。分かった項目だけを埋める。
	Object ObjectRef
	// At は変更を受け取った時刻（受け取った側の時計）。
	At time.Time
}
