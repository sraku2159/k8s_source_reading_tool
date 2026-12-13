package domain

import (
	"fmt"
	"unicode"
	"unicode/utf8"
)

// MaxSymbolLen は、関数のシンボルの長さ（バイト）の上限。Kubernetes の長いジェネリクスのシンボルでも数百バイトに収まる。
const MaxSymbolLen = 1024

// ValidateFunctionSymbol は、s が Go の関数のシンボルとして書ける文字だけでできているかを確かめる。使う人が書いた
// シンボルは、追跡の方式（eBPF のシンボルの検索、Delve の位置の指定）へそのまま渡すので、空白、制御文字、引用符、
// Delve の位置の書き方で意味を持つ「:」と「+」などを含むものは ErrInvalidArgument を包んで返す。
// 書ける文字は、文字、数字と「_ . / ( ) * - [ ] , ~ %」（%はパスの中のエスケープ）。
func ValidateFunctionSymbol(s string) error {
	switch {
	case s == "":
		return fmt.Errorf("function symbol is empty: %w", ErrInvalidArgument)
	case len(s) > MaxSymbolLen:
		return fmt.Errorf("function symbol is %d bytes, more than %d: %w", len(s), MaxSymbolLen, ErrInvalidArgument)
	case !utf8.ValidString(s):
		return fmt.Errorf("function symbol %q is not valid UTF-8: %w", s, ErrInvalidArgument)
	}
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || isSymbolPunct(r) {
			continue
		}
		return fmt.Errorf("function symbol %q has %q, which a Go symbol does not use: %w", s, r, ErrInvalidArgument)
	}
	return nil
}

func isSymbolPunct(r rune) bool {
	switch r {
	case '_', '.', '/', '(', ')', '*', '-', '[', ']', ',', '~', '%':
		return true
	}
	return false
}

// Validate は、定義をそれだけで確かめる: ID、コンポーネント、ステップの種類が空でない、関数のシンボルが
// ValidateFunctionSymbol を満たす、詳しさが知っている値、ValidatePoint と ValidateExprs を満たす。使う人が足す定義
// （usecase.ProbeOverrides）に使う。満たさなければ ErrInvalidArgument を包んで返す。式の名前がその位置で見えるかは
// 確かめない（追跡の方式の SetProbes が分かる範囲で確かめる。docs/decisions/0008-probe-expressions.md の「検査の分担」）。
func (p Probe) Validate() error {
	switch {
	case p.ID == "" || p.Component == "" || p.StepKind == "":
		return fmt.Errorf("probe %q (component %q, step kind %q) needs an ID, a component and a step kind: %w",
			p.ID, p.Component, p.StepKind, ErrInvalidArgument)
	case p.Detail != DetailStep && p.Detail != DetailFull:
		return fmt.Errorf("probe %q: unknown detail %q: %w", p.ID, p.Detail, ErrInvalidArgument)
	}
	if err := ValidateFunctionSymbol(p.Function); err != nil {
		return fmt.Errorf("probe %q: %w", p.ID, err)
	}
	if err := p.ValidatePoint(); err != nil {
		return err
	}
	return p.ValidateExprs()
}
