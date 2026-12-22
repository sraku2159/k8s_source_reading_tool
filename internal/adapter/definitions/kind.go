package definitions

import (
	"errors"
	"fmt"
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/catalogpb"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Kind は、外から足す・置き換えることのできる定義の種類1つ。定義を持つパッケージが値を返し、cmd/kaidoku-dev が
// registerDefinitions で登録する（登録のし方は cmd/kaidoku-dev/definitions.go）。External のほかの項目は必須。
type Kind[T any] struct {
	// Name は、種類の名前で、置き場の中のディレクトリの名前。
	Name domain.DefinitionKind
	// Builtin は、同梱の定義を返す。
	Builtin func() []T
	// Parse は、1つのファイルの中身を定義に直す。知らない項目は誤りにする（catalogpb.Unmarshal を使う）。
	Parse func([]byte) ([]T, error)
	// ID は、定義の ID。外の定義は、同じ ID の同梱の定義を置き換える。
	ID func(T) string
	// Validate は、重ねたあとの定義の集まりを確かめる。
	Validate func([]T) error
	// External は、外の定義1つにだけ求めること（取得元、名前の形など）を確かめる。なければ nil。
	External func(T) error
	// Check は、同じ置き場のほかの種類の定義との組み合わせを確かめる。なければ nil。
	Check func(Set, []T) error
}

// Overlay は、同梱の定義に s の外の定義を重ねる。外の定義に誤りがあれば、同梱の定義だけを使い、誤りを Errors に入れる
// （domain.OverlayDefinitions）。error は、k か同梱の定義の誤り（プログラムの誤り）のときだけ返す。
func (k Kind[T]) Overlay(s Set) (domain.DefinitionOverlay[T], error) {
	if k.Name == "" || k.Builtin == nil || k.Parse == nil || k.ID == nil || k.Validate == nil {
		return domain.DefinitionOverlay[T]{}, fmt.Errorf("definition kind %q needs a name, Builtin, Parse, ID and Validate: %w", k.Name, domain.ErrInvalidArgument)
	}
	validate := func(items []T) error {
		if err := k.Validate(items); err != nil || k.Check == nil {
			return err
		}
		return k.Check(s, items)
	}
	return domain.OverlayDefinitions(k.Name, k.Builtin(), k.layer(s), k.ID, validate)
}

// layer は、s のうち、種類 k の定義を読む。
func (k Kind[T]) layer(s Set) domain.DefinitionLayer[T] {
	l := domain.DefinitionLayer[T]{Errors: slices.Concat(s.whole, s.errs[k.Name])}
	for _, f := range s.files[k.Name] {
		l.Files = append(l.Files, f.Path)
		items, err := k.parse(f)
		if err != nil {
			l.Errors = append(l.Errors, k.fileError(f, err))
			continue
		}
		l.Items = append(l.Items, items...)
	}
	return l
}

func (k Kind[T]) parse(f File) ([]T, error) {
	items, err := k.Parse(f.data)
	if err != nil || k.External == nil {
		return items, err
	}
	for _, it := range items {
		if err := k.External(it); err != nil {
			return nil, fmt.Errorf("%q: %w", k.ID(it), err)
		}
	}
	return items, nil
}

// fileError は、ファイル f の誤り err を、分かれば項目の場所を分けて返す。
func (k Kind[T]) fileError(f File, err error) domain.DefinitionError {
	out := domain.DefinitionError{Kind: k.Name, File: f.Path, Reason: err.Error()}
	var fe *catalogpb.FieldError
	if errors.As(err, &fe) {
		out.Field, out.Reason = fe.Field, fe.Err.Error()
	}
	return out
}

// Report は、1つの種類の外の定義を重ねた結果のうち、画面に出すもの。
type Report struct {
	Kind domain.DefinitionKind
	// Files は、読んだファイル。
	Files []File
	// Replaced と Added は、外の定義で置き換えた・足した定義の ID。
	Replaced, Added []string
	// Errors は、外の定義の誤り。空でなければ、この種類は同梱の定義だけを使う。
	Errors []domain.DefinitionError
}

// Report は、Overlay の結果を、画面に出す形で返す。
func (k Kind[T]) Report(s Set) (Report, error) {
	o, err := k.Overlay(s)
	if err != nil {
		return Report{}, err
	}
	return Report{Kind: k.Name, Files: slices.Clone(s.files[k.Name]), Replaced: o.Replaced, Added: o.Added, Errors: o.Errors}, nil
}
