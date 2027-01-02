package gopls

import (
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestKindOf(t *testing.T) {
	tests := []struct {
		typ  string
		mods []string
		want domain.SourceTokenKind
		ok   bool
	}{
		{"keyword", nil, domain.SourceTokenKeyword, true},
		{"comment", nil, domain.SourceTokenComment, true},
		{"string", nil, domain.SourceTokenString, true},
		{"number", nil, domain.SourceTokenNumber, true},
		{"namespace", nil, domain.SourceTokenPackage, true},
		{"type", nil, domain.SourceTokenType, true},
		{"typeParameter", nil, domain.SourceTokenTypeParameter, true},
		{"parameter", nil, domain.SourceTokenParameter, true},
		{"variable", nil, domain.SourceTokenLocalVariable, true},
		{"variable", []string{"static"}, domain.SourceTokenPackageVariable, true},
		{"variable", []string{"readonly"}, domain.SourceTokenConstant, true},
		// パッケージの定数は readonly と static の両方が付くことがあるので、定数を先に見る。
		{"variable", []string{"readonly", "static"}, domain.SourceTokenConstant, true},
		{"property", nil, domain.SourceTokenField, true},
		{"function", nil, domain.SourceTokenFunction, true},
		{"method", nil, domain.SourceTokenMethod, true},
		{"label", nil, domain.SourceTokenLabel, true},
		{"operator", nil, 0, false},
		{"macro", nil, 0, false},
	}
	for _, tt := range tests {
		mods := map[string]bool{}
		for _, m := range tt.mods {
			mods[m] = true
		}
		got, ok := kindOf(tt.typ, mods)
		if got != tt.want || ok != tt.ok {
			t.Errorf("kindOf(%q, %v) = %v, %v, want %v, %v", tt.typ, tt.mods, got, ok, tt.want, tt.ok)
		}
	}
}

func TestDecodeSemanticTokens(t *testing.T) {
	legend := semanticLegend{
		TokenTypes:     []string{"keyword", "variable", "operator", "function", "comment"},
		TokenModifiers: []string{"readonly", "static"},
	}
	// 2行目の「挨拶」は UTF-8 で6バイト、UTF-16 で2つ。
	text := "var x = f()\nvar 挨拶 = 1 // c\n"
	tok := func(line, column, length int, kind domain.SourceTokenKind) domain.SourceToken {
		return domain.SourceToken{Line: line, Column: column, Length: length, Kind: kind}
	}
	want := []domain.SourceToken{
		tok(1, 1, 3, domain.SourceTokenKeyword),
		tok(1, 5, 1, domain.SourceTokenPackageVariable),
		tok(1, 9, 1, domain.SourceTokenFunction),
		tok(2, 1, 3, domain.SourceTokenKeyword),
		tok(2, 5, 6, domain.SourceTokenConstant),
		tok(2, 16, 4, domain.SourceTokenComment),
	}
	tests := []struct {
		encoding string
		data     []uint32
	}{
		{"utf-8", []uint32{
			0, 0, 3, 0, 0, // var
			0, 4, 1, 1, 2, // x（static）
			0, 2, 1, 2, 0, // =（operator は捨てる）
			0, 2, 1, 3, 0, // f
			0, 1, 2, 9, 0, // legend にない種類は捨てる
			1, 0, 3, 0, 0, // var
			0, 4, 6, 1, 1, // 挨拶（readonly）
			0, 2, 1, 2, 0, // =
			0, 0, 3, 1, 0, // 前の語と重なるので捨てる
			0, 9, 4, 4, 0, // // c
			0, 2, 9, 4, 0, // 行の外にはみ出すので捨てる
			5, 0, 1, 0, 0, // ない行
		}},
		{"utf-16", []uint32{
			0, 0, 3, 0, 0,
			0, 4, 1, 1, 2,
			0, 2, 1, 2, 0,
			0, 2, 1, 3, 0,
			1, 0, 3, 0, 0,
			0, 4, 2, 1, 1, // 挨拶は UTF-16 で2つ
			0, 3, 1, 2, 0, // = は UTF-16 の7
			0, 4, 4, 4, 0, // // c は UTF-16 の11
		}},
	}
	for _, tt := range tests {
		t.Run(tt.encoding, func(t *testing.T) {
			got := decodeSemanticTokens(tt.data, legend, text, tt.encoding)
			if !slices.Equal(got, want) {
				t.Errorf("decodeSemanticTokens =\n%+v\nwant\n%+v", got, want)
			}
			if err := domain.CheckSourceTokens([]byte(text), got); err != nil {
				t.Error(err)
			}
		})
	}
	if got := decodeSemanticTokens([]uint32{0, 0, 3}, legend, text, "utf-8"); len(got) != 0 {
		t.Errorf("a cut data = %+v, want none", got)
	}
}

func TestSemanticRanges(t *testing.T) {
	for name, tc := range map[string]struct {
		text string
		max  int
		want []lineRange
	}{
		"fits":           {"a\nb\n", 10, []lineRange{{0, 3}}},
		"split by lines": {"aa\nbb\ncc\n", 6, []lineRange{{0, 2}, {2, 4}}},
		"a long line":    {"a\nbbbbbbbb\nc", 4, []lineRange{{0, 1}, {1, 2}, {2, 3}}},
	} {
		if got := semanticRanges(tc.text, tc.max); !slices.Equal(got, tc.want) {
			t.Errorf("%s: semanticRanges = %v, want %v", name, got, tc.want)
		}
	}
}
