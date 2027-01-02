package usecase

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// DetailedFunctions は、UI で指定した詳しく記録する関数の一覧を持つ（docs/decisions/0019-detailed-functions.md）。
// 指定は次に記録を始めるとき（次の送信）から効き、記録の途中のトレースは変えない。プロセスは止めない。
// 一覧はメモリにだけ持ち、ツールを終えると消える。複数の goroutine から呼んでよい。
type DetailedFunctions struct {
	// defaultLimit は、回数を決めずに足したときの回数を返す。
	defaultLimit func() int

	mu  sync.Mutex
	fns []domain.DetailedFunction
}

// NewDetailedFunctions は、空の一覧を返す。回数を決めずに足した関数の回数は domain.DefaultCaptureLimit にする。
func NewDetailedFunctions() *DetailedFunctions {
	return NewDetailedFunctionsWithLimit(func() int { return domain.DefaultCaptureLimit })
}

// NewDetailedFunctionsWithLimit は、回数を決めずに足した関数の回数を defaultLimit で決める、空の一覧を返す。
func NewDetailedFunctionsWithLimit(defaultLimit func() int) *DetailedFunctions {
	return &DetailedFunctions{defaultLimit: defaultLimit}
}

// DefaultLimit は、回数を決めずに足したときの、いまの回数を返す。
func (d *DetailedFunctions) DefaultLimit() int { return d.defaultLimit() }

// List は、指定された関数をコンポーネント、関数の順に並べて返す。返したスライスを変えても一覧は変わらない。
func (d *DetailedFunctions) List() []domain.DetailedFunction {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.fns)
}

// Set は、関数を詳しく記録する関数にする。すでにあればスナップショットを取る回数を変える。f.Limit が
// 0 なら、いまの DefaultLimit の回数にし、あとで DefaultLimit が変わっても変えない。f が domain.DetailedFunction.Validate を
// 満たさなければ domain.ErrInvalidArgument を包んで返す。
func (d *DetailedFunctions) Set(_ context.Context, f domain.DetailedFunction) error {
	if err := f.Validate(); err != nil {
		return err
	}
	if f.Limit == 0 {
		f.Limit = d.defaultLimit()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.fns = withDetailed(d.fns, f)
	return nil
}

// Remove は、関数を詳しく記録する関数から外す。指定されていなければ domain.ErrNotFound を、コンポーネントか関数が
// 空なら domain.ErrInvalidArgument を包んで返す。
func (d *DetailedFunctions) Remove(_ context.Context, component domain.ComponentName, function string) error {
	key := domain.DetailedFunctionKey{Component: component, Function: function}
	if err := key.Validate(); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	next, ok := withoutDetailed(d.fns, key)
	if !ok {
		return fmt.Errorf("detailed function %s %s: %w", component, function, domain.ErrNotFound)
	}
	d.fns = next
	return nil
}

// withDetailed は、fns に f を足した（同じ鍵があれば置き換えた）新しい一覧を、鍵の順に並べて返す。fns は変えない。
func withDetailed(fns []domain.DetailedFunction, f domain.DetailedFunction) []domain.DetailedFunction {
	next, _ := withoutDetailed(fns, f.Key())
	next = append(next, f)
	slices.SortFunc(next, compareDetailed)
	return next
}

// withoutDetailed は、fns から key の関数を除いた新しい一覧と、除いたかを返す。fns は変えない。
func withoutDetailed(fns []domain.DetailedFunction, key domain.DetailedFunctionKey) ([]domain.DetailedFunction, bool) {
	next := slices.DeleteFunc(slices.Clone(fns), func(f domain.DetailedFunction) bool { return f.Key() == key })
	return next, len(next) != len(fns)
}

func compareDetailed(a, b domain.DetailedFunction) int {
	return cmp.Or(cmp.Compare(a.Component, b.Component), cmp.Compare(a.Function, b.Function))
}
