package contract

import (
	"bytes"
	"errors"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// BufferOverriderFixture は BufferOverrider の契約テストの入力。
type BufferOverriderFixture struct {
	Overrider port.BufferOverrider
	// Existing は、作業ツリーにあるファイルのリポジトリからの相対パス。
	Existing string
	// Content は、いま渡している path の中身と、渡しているかを返す（任意）。nil なら、中身は確かめず、error だけを確かめる。
	Content func(t *testing.T, path string) ([]byte, bool)
}

// RunBufferOverrider は、BufferOverrider の実装が満たすべき性質を確かめる。
func RunBufferOverrider(t *testing.T, newFixture func(t *testing.T) BufferOverriderFixture) {
	expect := func(t *testing.T, f BufferOverriderFixture, path string, want []byte, set bool) {
		t.Helper()
		if f.Content == nil {
			return
		}
		got, ok := f.Content(t, path)
		if ok != set || (set && !bytes.Equal(got, want)) {
			t.Errorf("content of %s = %q (set %v), want %q (set %v)", path, got, ok, want, set)
		}
	}

	t.Run("set replaces and clear restores", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		for _, c := range []string{"package a\n", "package a\n\nvar X = 1\n", "package a\n\nvar X = 1\n"} {
			must(t, f.Overrider.SetContent(ctx, f.Existing, []byte(c)), "SetContent")
			expect(t, f, f.Existing, []byte(c), true)
		}
		must(t, f.Overrider.ClearContent(ctx, f.Existing), "ClearContent")
		expect(t, f, f.Existing, nil, false)
		// 2回目の ClearContent は何もしない。
		must(t, f.Overrider.ClearContent(ctx, f.Existing), "ClearContent again")
	})

	t.Run("a file that is not on disk", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		const added = "contractadded/added.go"
		must(t, f.Overrider.SetContent(ctx, added, []byte("package contractadded\n")), "SetContent of an added file")
		expect(t, f, added, []byte("package contractadded\n"), true)
		must(t, f.Overrider.ClearContent(ctx, added), "ClearContent of an added file")
		expect(t, f, added, nil, false)
	})

	t.Run("clear without set", func(t *testing.T) {
		f := newFixture(t)
		must(t, f.Overrider.ClearContent(testContext(t), f.Existing), "ClearContent")
		expect(t, f, f.Existing, nil, false)
	})

	t.Run("invalid paths", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		for _, p := range []string{"", "../outside.go", "/etc/passwd", "a/../../b.go"} {
			if err := f.Overrider.SetContent(ctx, p, []byte("package x\n")); !errors.Is(err, domain.ErrInvalidPath) {
				t.Errorf("SetContent(%q): err = %v, want ErrInvalidPath", p, err)
			}
			if err := f.Overrider.ClearContent(ctx, p); !errors.Is(err, domain.ErrInvalidPath) {
				t.Errorf("ClearContent(%q): err = %v, want ErrInvalidPath", p, err)
			}
		}
	})
}
