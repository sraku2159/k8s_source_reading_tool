package definitions

import (
	"fmt"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Whole は、1つのファイルに表の全部を書く種類（ビルドの方法、gopls、Delve など）の Kind を返す。定義は1つだけで、ID は種類の
// 名前。外のファイルは、デフォルトの定義をまるごと置き換える（2つ置くとエラー）。load は、1つのファイルの中身を読んで確かめる。
// いまの定義は CurrentWhole で得る。
func Whole[T any](name domain.DefinitionKind, builtin func() T, load func([]byte) (T, error)) Kind[T] {
	return Kind[T]{
		Name:    name,
		Builtin: func() []T { return []T{builtin()} },
		Parse: func(b []byte) ([]T, error) {
			d, err := load(b)
			if err != nil {
				return nil, err
			}
			return []T{d}, nil
		},
		ID: func(T) string { return string(name) },
		Validate: func(items []T) error {
			if len(items) != 1 {
				return fmt.Errorf("%d definitions, want one: %w", len(items), domain.ErrInvalidArgument)
			}
			return nil
		},
	}
}

// CurrentWhole は、Whole で作った種類 k の、いまの定義を返す関数を返す（Kind.Current）。
func CurrentWhole[T any](k Kind[T], s *Store) (func() T, error) {
	current, err := k.Current(s)
	if err != nil {
		return nil, err
	}
	return func() T { return current()[0] }, nil
}
