package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 拡張点: メモの保存先（docs/decisions/0043-notes.md）。1件ずつまとめて読み書きする。

// NoteStore はメモを残し、返し、置き換え、消す。
type NoteStore interface {
	// Create はメモを残し、その ID を返す。n.ID が空なら保存先が決める。空でなければその ID で残し、前からあれば（読めないものも）
	// 上書きせずに domain.ErrAlreadyExists を返す（途中で止まった引き継ぎをやり直しても、同じメモを2件にしないため）。
	// CreatedAt と UpdatedAt は保存先が決める（渡した値は使わない）。n が domain.Note.Validate を満たさないか、ID が
	// domain.NoteID.Valid でなければ、domain.ErrInvalidArgument を返す。引数の n（スライスを含む）は書き換えない。
	Create(ctx context.Context, n domain.Note) (domain.NoteID, error)
	// Get はメモを返す。知らない ID には domain.ErrNotFound を返す。
	Get(ctx context.Context, id domain.NoteID) (domain.Note, error)
	// List はすべてのメモを UpdatedAt の新しいものから順に返す（同じ時刻なら ID の順）。メモがなければ空を返す。
	// 保存先にあるのに読めないメモがあれば、読めたメモと一緒に、読めなかったものを持つ *domain.UnreadableError を返す
	// （ほかのエラーのときは、メモを返さない）。
	List(ctx context.Context) ([]domain.Note, error)
	// Update は n.ID のメモを n で置き換える。CreatedAt は前のまま、UpdatedAt は保存先が決める。
	// 知らない ID には domain.ErrNotFound を、n が domain.Note.Validate を満たさないときはそのエラーを返す。
	// 引数の n（スライスを含む）は書き換えない。
	Update(ctx context.Context, n domain.Note) error
	// Delete はメモを消す。付いている先は消さない。知らない ID には domain.ErrNotFound を返す。
	Delete(ctx context.Context, id domain.NoteID) error
}
