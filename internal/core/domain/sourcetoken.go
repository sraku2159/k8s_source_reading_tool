package domain

import (
	"bytes"
	"fmt"
)

// SourceTokenKind は、ソースの中の語の種類。画面で語ごとに色を変えるのに使う
// （docs/decisions/0034-source-token-colors.md）。ゼロ値は種類がないことを表し、SourceToken には使わない。
type SourceTokenKind int

const (
	// SourceTokenKeyword は Go のキーワード（func、if、return など）。
	SourceTokenKeyword SourceTokenKind = iota + 1
	// SourceTokenComment はコメント。
	SourceTokenComment
	// SourceTokenString は文字列と rune のリテラル。
	SourceTokenString
	// SourceTokenNumber は数値のリテラル。
	SourceTokenNumber
	// SourceTokenPackage は、import したパッケージの名前と、package の宣言の名前。
	SourceTokenPackage
	// SourceTokenType は型の名前（int や error のような Go が宣言している型を含む）。
	SourceTokenType
	// SourceTokenTypeParameter は型パラメータ。
	SourceTokenTypeParameter
	// SourceTokenParameter は関数の引数と、名前の付いた戻り値。
	SourceTokenParameter
	// SourceTokenLocalVariable は、関数の中で宣言した変数。
	SourceTokenLocalVariable
	// SourceTokenPackageVariable は、パッケージに宣言した変数。
	SourceTokenPackageVariable
	// SourceTokenConstant は定数（true、false、nil を含む）。
	SourceTokenConstant
	// SourceTokenField は構造体のフィールド。
	SourceTokenField
	// SourceTokenFunction は関数（len や append のような Go が宣言している関数を含む）。
	SourceTokenFunction
	// SourceTokenMethod はメソッドと、interface のメソッド。
	SourceTokenMethod
	// SourceTokenLabel は、break や goto で指すラベル。
	SourceTokenLabel
)

// sourceTokenKindNames は、種類ごとの名前（エラーの文とテストの出力に使う）。
var sourceTokenKindNames = map[SourceTokenKind]string{
	SourceTokenKeyword:         "keyword",
	SourceTokenComment:         "comment",
	SourceTokenString:          "string",
	SourceTokenNumber:          "number",
	SourceTokenPackage:         "package",
	SourceTokenType:            "type",
	SourceTokenTypeParameter:   "typeParameter",
	SourceTokenParameter:       "parameter",
	SourceTokenLocalVariable:   "localVariable",
	SourceTokenPackageVariable: "packageVariable",
	SourceTokenConstant:        "constant",
	SourceTokenField:           "field",
	SourceTokenFunction:        "function",
	SourceTokenMethod:          "method",
	SourceTokenLabel:           "label",
}

// Valid は、k が決まった種類のどれかであること。
func (k SourceTokenKind) Valid() bool {
	_, ok := sourceTokenKindNames[k]
	return ok
}

// String は種類の名前。決まった種類でなければ数を返す。
func (k SourceTokenKind) String() string {
	if n, ok := sourceTokenKindNames[k]; ok {
		return n
	}
	return fmt.Sprintf("SourceTokenKind(%d)", int(k))
}

// SourceToken は、ソースの中の1つの語の範囲と種類。範囲は1行の中に収まる（複数行のコメントや文字列は行ごとに分ける）。
// 行と列は1から数え、列と長さはバイトで数える（Position と同じ決まり）。
type SourceToken struct {
	Line   int
	Column int
	Length int
	Kind   SourceTokenKind
}

// End は、語のすぐ後ろの列（Column + Length）。
func (t SourceToken) End() int {
	return t.Column + t.Length
}

// CheckSourceTokens は、tokens が content（ファイル全体の中身）の語として正しい形かを確かめる。正しい形とは、
// どの語も決まった種類で、長さが1以上で、content のある行の中に収まり、位置の順に並び、重ならないこと。
// 正しくなければ、最初に見つけたエラーを ErrInvalidArgument で包んで返す。
func CheckSourceTokens(content []byte, tokens []SourceToken) error {
	widths := lineWidths(content)
	for i, t := range tokens {
		switch {
		case !t.Kind.Valid():
			return fmt.Errorf("token %d %+v: kind %v is not known: %w", i, t, t.Kind, ErrInvalidArgument)
		case t.Length < 1:
			return fmt.Errorf("token %d %+v: length is not positive: %w", i, t, ErrInvalidArgument)
		case t.Line < 1 || t.Line > len(widths):
			return fmt.Errorf("token %d %+v: line is outside 1..%d: %w", i, t, len(widths), ErrInvalidArgument)
		case t.Column < 1 || t.End()-1 > widths[t.Line-1]:
			return fmt.Errorf("token %d %+v: columns are outside the line of %d bytes: %w", i, t, widths[t.Line-1], ErrInvalidArgument)
		}
		if i == 0 {
			continue
		}
		if p := tokens[i-1]; p.Line > t.Line || (p.Line == t.Line && p.End() > t.Column) {
			return fmt.Errorf("token %d %+v: overlaps or comes before token %d %+v: %w", i, t, i-1, p, ErrInvalidArgument)
		}
	}
	return nil
}

// lineWidths は、content の行ごとのバイトの数（改行は数えない。\r\n の \r も数えない）。最後の改行のあとの
// 空の行は数えない。
func lineWidths(content []byte) []int {
	lines := bytes.Split(content, []byte("\n"))
	if len(lines) > 1 && len(lines[len(lines)-1]) == 0 {
		lines = lines[:len(lines)-1]
	}
	widths := make([]int, len(lines))
	for i, l := range lines {
		widths[i] = len(bytes.TrimSuffix(l, []byte("\r")))
	}
	return widths
}
