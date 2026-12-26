package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 拡張点: オブジェクトの種類の追加（CRD、拡張 API サーバーのリソースなど）。

// ObjectTypeSource は、オブジェクトの種類、フィールドのツリー、テンプレートを返す。
type ObjectTypeSource interface {
	ListKinds(ctx context.Context) ([]domain.GroupVersionKind, error)
	// Schema は種類のフィールドのツリーを返す。根は object 型。知らない種類には domain.ErrNotFound を返す。
	Schema(ctx context.Context, gvk domain.GroupVersionKind) (domain.FieldSchema, error)
	// Template は種類のテンプレートの YAML を返す。知らない種類には domain.ErrNotFound を返す。
	Template(ctx context.Context, gvk domain.GroupVersionKind) ([]byte, error)
}

// ObjectSubmitter はオブジェクトをクラスタに送信する。
type ObjectSubmitter interface {
	// Submit は操作を行う。作成で同じ名前のものがあれば domain.ErrAlreadyExists、
	// 更新と削除で対象がなければ domain.ErrNotFound を返す。
	Submit(ctx context.Context, obj domain.Object, op domain.Operation) (domain.SubmitResult, error)
}

// ObjectWatcher は、オブジェクトの変更を受け取る。追跡の負荷を測るときに、追跡に頼らずに送信した処理が落ち着いた
// 時刻を知るのに使う（#396）。
type ObjectWatcher interface {
	// WatchChanges は、namespace の中のオブジェクトの変更（作成、更新、削除）を、受け取った順に流すチャネルを返す。
	// namespace が空ならすべての namespace を見る。返った時点で見始めており、それより後の変更を流す（前の変更は
	// 流さない）。種類は問わないが、Event のように変更を記録するためのオブジェクトは除いてよい。チャネルは ctx が
	// 終わると閉じる。見続けられなくなったときも閉じる。
	WatchChanges(ctx context.Context, namespace string) (<-chan domain.ObjectChange, error)
}
