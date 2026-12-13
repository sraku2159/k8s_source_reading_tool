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

// FieldSchema はフィールドの木。フィールドの説明、フォームの選択肢、テンプレートの元にする。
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
	OperationCreate Operation = "create"
	OperationUpdate Operation = "update"
	OperationDelete Operation = "delete"
)

// Object は送信するオブジェクト。Manifest は YAML か JSON。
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
	// OwnerUID は、持ち主（ownerReferences のうち controller のもの）の UID。Pod なら ReplicaSet の UID。
	OwnerUID string
}

// ObjectChange は、オブジェクトの変更（作成、更新、削除）を受け取ったこと。追跡に頼らずに、送信した処理が
// 落ち着いた時刻を知るのに使う（追跡の負荷の計測、#396）。
type ObjectChange struct {
	// Object は変更されたオブジェクト。分かった項目だけを埋める。
	Object ObjectRef
	// At は変更を受け取った時刻（受け取った側の時計）。
	At time.Time
}
