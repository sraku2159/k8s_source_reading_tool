package definitions

import (
	"fmt"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Whole は、1つのファイルに表をまるごと書く種類を返す（公式ドキュメントの読み方など、ID で分けて重ねる項目のないもの）。
// 外の定義は、置き場にファイルを1つだけ置き、同梱の表をまるごと置き換える。load は、ファイルの中身を確かめて表に直す。
// ID には種類の名前を使う。
func Whole[T any](name domain.DefinitionKind, builtin func() T, load func([]byte) (T, error)) Kind[T] {
	return Kind[T]{
		Name:    name,
		Builtin: func() []T { return []T{builtin()} },
		Parse: func(b []byte) ([]T, error) {
			t, err := load(b)
			if err != nil {
				return nil, err
			}
			return []T{t}, nil
		},
		ID: func(T) string { return string(name) },
		Validate: func(ts []T) error {
			if len(ts) != 1 {
				return fmt.Errorf("got %d %s tables, want one: %w", len(ts), name, domain.ErrInvalidArgument)
			}
			return nil
		},
	}
}

// CurrentWhole は、Whole の作った種類 k の、いまの表を返す関数を返す。使い方は Current と同じ。
func (k Kind[T]) CurrentWhole(s *Store) (func() T, error) {
	current, err := k.Current(s)
	if err != nil {
		return nil, err
	}
	if n := len(current()); n != 1 {
		return nil, fmt.Errorf("definition kind %q has %d tables, want one: %w", k.Name, n, domain.ErrInvalidArgument)
	}
	return func() T { return current()[0] }, nil
}
