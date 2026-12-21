package contract

import (
	"errors"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// TokenClassifierFixture は TokenClassifier の契約テストの入力。
type TokenClassifierFixture struct {
	Classifier port.TokenClassifier
	// Existing は、作業ツリーにあるファイルのリポジトリからの相対パス。
	Existing string
	// ReadExisting は、Classifier が読む Existing の中身を返す。
	ReadExisting func(t *testing.T) []byte
	// Want は、Existing の語のうち、必ず返すもの（位置と種類）。1つ以上渡す。
	Want []domain.SourceToken
	// Overrider は、Classifier に中身を渡す BufferOverrider（任意。ふつうは Classifier と同じもの）。渡すと、
	// Existing の先頭に1行足した中身を渡したとき Want が1行下にずれ、外すと元に戻ることを確かめる。
	Overrider port.BufferOverrider
}

// RunTokenClassifier は、TokenClassifier の実装が満たすべき性質を確かめる。
func RunTokenClassifier(t *testing.T, newFixture func(t *testing.T) TokenClassifierFixture) {
	// expect は、path の語が content の語として正しい形で、want をすべて含むことを確かめる。
	expect := func(t *testing.T, f TokenClassifierFixture, content []byte, want []domain.SourceToken) {
		t.Helper()
		got, err := f.Classifier.Tokens(testContext(t), f.Existing)
		must(t, err, "Tokens")
		if err := domain.CheckSourceTokens(content, got); err != nil {
			t.Errorf("Tokens(%q): %v", f.Existing, err)
		}
		for _, w := range want {
			if !slices.Contains(got, w) {
				t.Errorf("Tokens(%q) does not contain %+v (%v)", f.Existing, w, w.Kind)
			}
		}
	}

	t.Run("tokens of a file", func(t *testing.T) {
		f := newFixture(t)
		if len(f.Want) == 0 {
			t.Fatal("the fixture has no Want")
		}
		expect(t, f, f.ReadExisting(t), f.Want)
	})

	t.Run("tokens follow the given content", func(t *testing.T) {
		f := newFixture(t)
		if f.Overrider == nil {
			t.Skip("no Overrider in the fixture")
		}
		ctx := testContext(t)
		content := f.ReadExisting(t)
		added := append([]byte("// added by the contract test\n"), content...)
		must(t, f.Overrider.SetContent(ctx, f.Existing, added), "SetContent")
		down := make([]domain.SourceToken, len(f.Want))
		for i, w := range f.Want {
			w.Line++
			down[i] = w
		}
		expect(t, f, added, append(down, domain.SourceToken{Line: 1, Column: 1, Length: len("// added by the contract test"), Kind: domain.SourceTokenComment}))
		must(t, f.Overrider.ClearContent(ctx, f.Existing), "ClearContent")
		expect(t, f, content, f.Want)
	})

	t.Run("a missing file", func(t *testing.T) {
		f := newFixture(t)
		if _, err := f.Classifier.Tokens(testContext(t), "contractmissing/missing.go"); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("Tokens of a missing file: err = %v, want ErrNotFound", err)
		}
	})

	t.Run("invalid paths", func(t *testing.T) {
		f := newFixture(t)
		for _, p := range []string{"", "../outside.go", "/etc/passwd", "a/../../b.go"} {
			if _, err := f.Classifier.Tokens(testContext(t), p); !errors.Is(err, domain.ErrInvalidPath) {
				t.Errorf("Tokens(%q): err = %v, want ErrInvalidPath", p, err)
			}
		}
	})
}
