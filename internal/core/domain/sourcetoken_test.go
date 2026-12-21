package domain

import (
	"errors"
	"testing"
)

func TestCheckSourceTokens(t *testing.T) {
	content := []byte("package a\r\n\nfunc f(x int) {}\n")
	tok := func(line, column, length int, kind SourceTokenKind) SourceToken {
		return SourceToken{Line: line, Column: column, Length: length, Kind: kind}
	}
	tests := []struct {
		name   string
		tokens []SourceToken
		ok     bool
	}{
		{"none", nil, true},
		{"well formed", []SourceToken{
			tok(1, 1, 7, SourceTokenKeyword), tok(1, 9, 1, SourceTokenPackage),
			tok(3, 1, 4, SourceTokenKeyword), tok(3, 6, 1, SourceTokenFunction),
			tok(3, 8, 1, SourceTokenParameter), tok(3, 10, 3, SourceTokenType),
		}, true},
		{"touching tokens", []SourceToken{tok(3, 6, 1, SourceTokenFunction), tok(3, 7, 1, SourceTokenKeyword)}, true},
		{"unknown kind", []SourceToken{tok(1, 1, 7, 0)}, false},
		{"zero length", []SourceToken{tok(1, 1, 0, SourceTokenKeyword)}, false},
		{"line zero", []SourceToken{tok(0, 1, 1, SourceTokenKeyword)}, false},
		{"after the last line", []SourceToken{tok(4, 1, 1, SourceTokenKeyword)}, false},
		{"column zero", []SourceToken{tok(1, 0, 1, SourceTokenKeyword)}, false},
		{"past the line end (\\r is not counted)", []SourceToken{tok(1, 9, 2, SourceTokenPackage)}, false},
		{"on an empty line", []SourceToken{tok(2, 1, 1, SourceTokenKeyword)}, false},
		{"overlapping", []SourceToken{tok(3, 1, 4, SourceTokenKeyword), tok(3, 4, 1, SourceTokenFunction)}, false},
		{"out of order", []SourceToken{tok(3, 1, 4, SourceTokenKeyword), tok(1, 1, 7, SourceTokenKeyword)}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckSourceTokens(content, tt.tokens)
			if tt.ok && err != nil {
				t.Errorf("CheckSourceTokens = %v, want nil", err)
			}
			if !tt.ok && !errors.Is(err, ErrInvalidArgument) {
				t.Errorf("CheckSourceTokens = %v, want ErrInvalidArgument", err)
			}
		})
	}
}

func TestSourceTokenKindString(t *testing.T) {
	if got := SourceTokenLocalVariable.String(); got != "localVariable" {
		t.Errorf("String() = %q, want localVariable", got)
	}
	if got := SourceTokenKind(0).String(); got != "SourceTokenKind(0)" {
		t.Errorf("String() = %q, want SourceTokenKind(0)", got)
	}
	if SourceTokenKind(0).Valid() || !SourceTokenLabel.Valid() {
		t.Error("Valid() is wrong for 0 or SourceTokenLabel")
	}
}
