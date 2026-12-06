package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 拡張点: オブジェクトの種類の追加（CRD、拡張 API サーバーのリソースなど）。

// ObjectTypeSource は、オブジェクトの種類、フィールドの木、テンプレートを返す。
type ObjectTypeSource interface {
	ListKinds(ctx context.Context) ([]domain.GroupVersionKind, error)
	// Schema は種類のフィールドの木を返す。根は object 型。知らない種類には domain.ErrNotFound を返す。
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
