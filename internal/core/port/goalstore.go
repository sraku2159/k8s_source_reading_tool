package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 拡張点: ゴールの保存先（docs/decisions/0031-goal-store.md）。ゴールの中身はゴールごとにまとめて読み書きする。

// GoalStore は、ゴールを残し、返し、置き換え、消す。
type GoalStore interface {
	// Create はゴールを残し、その ID を返す。ID、CreatedAt、UpdatedAt は保存先が決める（渡した値は使わない）。
	// 返した ID は Get と List にすぐに現れる。g が domain.Goal.Validate を満たさないときはそのエラーを返す。
	// 引数の g（スライスを含む）は書き換えない。
	Create(ctx context.Context, g domain.Goal) (domain.GoalID, error)
	// Get はゴールを返す。知らない ID には domain.ErrNotFound を返す。
	Get(ctx context.Context, id domain.GoalID) (domain.Goal, error)
	// List は、すべてのゴールを UpdatedAt の新しいものから順に返す（同じ時刻なら後に残したものが先）。ゴールがなければ空を返す。
	// 保存先にあるのに読めないゴールがあれば、読めたゴールと一緒に、読めなかったものを持つ *domain.UnreadableError を返す
	// （ほかのエラーのときは、ゴールを返さない）。読めないゴールは、Create でも上書きしない。
	List(ctx context.Context) ([]domain.Goal, error)
	// Update は、g.ID のゴールを g で置き換える。CreatedAt は前のまま、UpdatedAt は保存先が決める。
	// 知らない ID には domain.ErrNotFound を、g が domain.Goal.Validate を満たさないときはそのエラーを返す。
	// 引数の g（スライスを含む）は書き換えない。
	Update(ctx context.Context, g domain.Goal) error
	// Delete はゴールを消す。結んだトレースやスナップショットは消さない。知らない ID には domain.ErrNotFound を返す。
	Delete(ctx context.Context, id domain.GoalID) error
}
