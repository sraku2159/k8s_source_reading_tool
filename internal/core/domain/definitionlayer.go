package domain

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// このファイルは、デフォルトの定義に外から渡す定義を重ねる決まり（docs/decisions/0036-dynamic-capabilities.md の「外部注入」）を
// まとめる。定義の種類（コンポーネント、観測する箇所、関連付けのルールなど）によらず同じ決まりにするので、種類ごとの
// 読み手は、読んだ定義とエラーを DefinitionLayer に入れて OverlayDefinitions に渡すだけにする。

// DefinitionKind は定義の種類（例: components、probes、rules）。外の定義のディレクトリの、種類ごとのディレクトリの名前に合わせる。
type DefinitionKind string

// DefinitionError は、外の定義のエラー1つ。どのファイルのどの項目が、なぜエラーかを画面に出すのに使う。
type DefinitionError struct {
	// Kind は定義の種類。
	Kind DefinitionKind
	// File はエラーのあるファイル。外の定義のディレクトリからの相対パスで書く。ファイルによらないエラー（ディレクトリが読めないなど）は空。
	File string
	// Field はエラーのある項目のパス（例: components[2].args）。分からなければ空。
	Field string
	// Reason はエラーの理由。
	Reason string
}

func (e DefinitionError) Error() string {
	var b strings.Builder
	b.WriteString(string(e.Kind))
	if e.File != "" {
		b.WriteString(" " + e.File)
	}
	if e.Field != "" {
		b.WriteString(" " + e.Field)
	}
	b.WriteString(": " + e.Reason)
	return b.String()
}

// DefinitionFile は、外の定義のディレクトリから読んだファイル。
type DefinitionFile struct {
	// Path は、ディレクトリからの相対パス（例: sources/kubernetes.yaml）。
	Path string
	// SHA256 は、中身のハッシュ（16進）。
	SHA256 string
}

// DefinitionKindReport は、1つの種類の外の定義を重ねた結果のうち、画面に出すもの。
type DefinitionKindReport struct {
	Kind DefinitionKind
	// Files は、読んだファイル。空なら、この種類はデフォルトの定義だけを使う。
	Files []DefinitionFile
	// Replaced と Added は、外の定義で置き換えた・足した定義の ID。
	Replaced, Added []string
	// Errors は、外の定義のエラー。空でなければ、この種類はデフォルトの定義だけを使う。
	Errors []DefinitionError
}

// DefinitionReport は、外の定義のディレクトリを読んだ結果。
type DefinitionReport struct {
	// Dir は、読んだディレクトリ。外の定義を渡していなければ空。
	Dir string
	// Kinds は、種類ごとの結果。外の定義のない種類も、名前の順に並べる。
	Kinds []DefinitionKindReport
	// Unused は、どの種類にも当たらないもの。
	Unused []DefinitionError
}

// DefinitionLayer は、外の定義のディレクトリから読んだ1つの種類の定義と、読むときに見つかったエラー。
type DefinitionLayer[T any] struct {
	// Files は読んだファイル（外の定義のディレクトリからの相対パス）。読み込んだものを画面に出すのに使う。
	Files []string
	// Items は読めた定義。Errors が空でなければ使わない。
	Items []T
	// Errors は読むときに見つかったエラー（形が違う、知らない項目があるなど）。
	Errors []DefinitionError
}

// DefinitionOverlay は、デフォルトの定義に外の定義を重ねた結果。
type DefinitionOverlay[T any] struct {
	// Items は使う定義。外の定義にエラーがあればデフォルトの定義だけ（その種類は半分だけ効く形にしない）。
	Items []T
	// UsedExternal は、外の定義を重ねたこと。外の定義がない（Files も Items も空）か、エラーで使わなかったときは false。
	UsedExternal bool
	// Replaced は、外の定義で置き換えたデフォルトの定義の ID。Added は、外の定義で足した ID。どちらも ID の順。
	Replaced []string
	Added    []string
	// Errors は、外の定義のエラー。空でなければ Items はデフォルトの定義だけ。
	Errors []DefinitionError
}

// OverlayDefinitions は、デフォルトの定義 builtin に外の定義 external を、id が返す ID で重ねる。同じ ID の定義は外の定義で
// 置き換え、新しい ID の定義は builtin のあとに external の順で足す。builtin の順は保つ。
//
// 次のときは外の定義を使わず、デフォルトの定義だけを返し、理由を Errors に入れる。
//   - external.Errors が空でない（読むときのエラー）。
//   - 外の定義の中で ID が重なる。
//   - 重ねた結果が validate を通らない（validate が nil なら確かめない）。
//
// builtin 自体のエラー（ID の重なりや validate を通らないこと）は外の定義のエラーではないので、error で返す。
func OverlayDefinitions[T any](kind DefinitionKind, builtin []T, external DefinitionLayer[T], id func(T) string, validate func([]T) error) (DefinitionOverlay[T], error) {
	if _, err := indexByID(builtin, id); err != nil {
		return DefinitionOverlay[T]{}, fmt.Errorf("builtin %s definitions: %w", kind, err)
	}
	if validate != nil {
		if err := validate(builtin); err != nil {
			return DefinitionOverlay[T]{}, fmt.Errorf("builtin %s definitions: %w", kind, err)
		}
	}
	builtinOnly := func(errs []DefinitionError) DefinitionOverlay[T] {
		return DefinitionOverlay[T]{Items: slices.Clone(builtin), Errors: errs}
	}
	if len(external.Errors) > 0 {
		errs := slices.Clone(external.Errors)
		for i := range errs {
			if errs[i].Kind == "" {
				errs[i].Kind = kind
			}
		}
		return builtinOnly(errs), nil
	}
	if len(external.Files) == 0 && len(external.Items) == 0 {
		return builtinOnly(nil), nil
	}
	ext, err := indexByID(external.Items, id)
	if err != nil {
		return builtinOnly([]DefinitionError{{Kind: kind, Reason: err.Error()}}), nil
	}
	out := DefinitionOverlay[T]{UsedExternal: true}
	out.Items = make([]T, 0, len(builtin)+len(external.Items))
	seen := make(map[string]bool, len(builtin))
	for _, b := range builtin {
		k := id(b)
		seen[k] = true
		if i, ok := ext[k]; ok {
			out.Items = append(out.Items, external.Items[i])
			out.Replaced = append(out.Replaced, k)
			continue
		}
		out.Items = append(out.Items, b)
	}
	for _, e := range external.Items {
		if k := id(e); !seen[k] {
			out.Items = append(out.Items, e)
			out.Added = append(out.Added, k)
		}
	}
	if validate != nil {
		if err := validate(out.Items); err != nil {
			return builtinOnly([]DefinitionError{{Kind: kind, Reason: "the definitions combined with the builtin ones are invalid: " + err.Error()}}), nil
		}
	}
	slices.Sort(out.Replaced)
	slices.Sort(out.Added)
	return out, nil
}

// indexByID は、items の ID から添え字を引く表を返す。ID が空か重なれば error を返す。
func indexByID[T any](items []T, id func(T) string) (map[string]int, error) {
	idx := make(map[string]int, len(items))
	var dup []string
	for i, it := range items {
		k := id(it)
		if k == "" {
			return nil, fmt.Errorf("definition %d has no ID: %w", i, ErrInvalidArgument)
		}
		if _, ok := idx[k]; ok {
			dup = append(dup, k)
			continue
		}
		idx[k] = i
	}
	if len(dup) > 0 {
		slices.SortFunc(dup, cmp.Compare)
		return nil, fmt.Errorf("duplicate IDs %s: %w", strings.Join(slices.Compact(dup), ", "), ErrInvalidArgument)
	}
	return idx, nil
}
