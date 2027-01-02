package contract

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// LibrarySourceFixture は LibrarySource の契約テストの入力。
type LibrarySourceFixture struct {
	Source port.LibrarySource
	// Cases は、手に入るファイル。標準ライブラリのファイルと、モジュールのファイルを1つ以上ずつ入れる。
	Cases []LibraryCase
	// Missing は、ライブラリのファイルの形をしていて、手に入らないファイルの絶対パス。
	Missing string
	// Outside は、ライブラリのファイルでない絶対パス。ほんとうにあるファイルを1つ以上入れる。
	Outside []string
}

// LibraryCase は、手に入るファイル1つ。File は Locate に渡すパス、Want は Locate が返すもの。
type LibraryCase struct {
	File    string
	Want    domain.LibraryFile
	Content []byte
	// Permalink は、3 行目の URL。リポジトリが分からないファイルなら空。
	Permalink string
}

// RunLibrarySource は LibrarySource の契約テスト。
func RunLibrarySource(t *testing.T, newFixture func(t *testing.T) LibrarySourceFixture) {
	t.Run("Files", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		var std, module bool
		for _, c := range f.Cases {
			std, module = std || c.Want.Module == "", module || c.Want.Module != ""
			got, err := f.Source.Locate(ctx, c.File)
			must(t, err, "Locate("+c.File+")")
			if got != c.Want {
				t.Errorf("Locate(%q) = %+v, want %+v", c.File, got, c.Want)
			}
			again, err := f.Source.Locate(ctx, got.File)
			must(t, err, "Locate the returned file")
			if again != got {
				t.Errorf("Locate(%q) = %+v, want the same file %+v", got.File, again, got)
			}
			content, err := f.Source.ReadFile(ctx, got)
			must(t, err, "ReadFile("+got.File+")")
			if !bytes.Equal(content, c.Content) {
				t.Errorf("ReadFile(%q) = %q, want %q", got.File, content, c.Content)
			}
			link, err := f.Source.Permalink(ctx, got, 3)
			if c.Permalink == "" {
				expectErrorIs(t, err, domain.ErrNotFound, "Permalink("+got.File+")")
				continue
			}
			must(t, err, "Permalink("+got.File+")")
			if link != c.Permalink {
				t.Errorf("Permalink(%q, 3) = %q, want %q", got.File, link, c.Permalink)
			}
		}
		if !std || !module {
			t.Error("the fixture needs a file of the standard library and a file of a module")
		}
	})

	t.Run("Missing", func(t *testing.T) {
		f := newFixture(t)
		_, err := f.Source.Locate(testContext(t), f.Missing)
		expectErrorIs(t, err, domain.ErrNotFound, "Locate a missing file")
	})

	t.Run("Outside", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		for _, p := range append([]string{"", "net/net.go", "../net.go"}, f.Outside...) {
			_, err := f.Source.Locate(ctx, p)
			expectErrorIs(t, err, domain.ErrInvalidPath, fmt.Sprintf("Locate(%q)", p))
			_, err = f.Source.ReadFile(ctx, domain.LibraryFile{File: p})
			expectErrorIs(t, err, domain.ErrInvalidPath, fmt.Sprintf("ReadFile(%q)", p))
			if err != nil && strings.Contains(err.Error(), "no such file") {
				t.Errorf("ReadFile(%q) error tells whether the file exists: %v", p, err)
			}
		}
	})
}
