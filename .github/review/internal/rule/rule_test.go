package rule

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"kaidoku-review/internal/diff"
)

func TestCheck(t *testing.T) {
	const port = "package port\n\ntype A interface {\n\tF()\n}\n"
	for _, tt := range []struct {
		name    string
		old     map[string]string // 変えていないファイル
		changed map[string]string // 全体を足したファイル
		want    []string
	}{
		{"ないファイルを指すコメント", map[string]string{"docs/decisions/0001-a.md": ""},
			map[string]string{"internal/a/a.go": "package a\n\n// docs/decisions/0001-a.md と docs/decisions/0002-b.md を見る。\n"}, []string{"internal/a/a.go:3"}},
		{"ないファイルを指すリンク", map[string]string{"docs/b.md": ""}, map[string]string{"docs/a.md": "[b](b.md#x) [c](c.md) [外](https://example.com/c.md)\n"}, []string{"docs/a.md:1"}},
		{"標準ライブラリのパスと例の名前", nil, map[string]string{"internal/a/a.go": "package a\n\n// internal/abi/type.go と docs/x/y.md\n"}, nil},
		{"テストの中の名前", nil, map[string]string{"internal/a/a_test.go": "package a\n\n// internal/a/none.go\n"}, nil},
		{"別の関数の説明", nil, map[string]string{"internal/a/a.go": "package a\n\n// f は、x を返す。\n// g は、y を返す。\nfunc g() {}\n\nfunc f() {}\n"}, []string{"internal/a/a.go:3"}},
		{"自分の説明", nil, map[string]string{"internal/a/a.go": "package a\n\n// f は、g を呼ぶ。\nfunc f() { g() }\n\nfunc g() {}\n"}, nil},
		{"読めない Go", nil, map[string]string{"internal/a/a.go": "package\n"}, nil},
		{"続いた説明", nil, map[string]string{"ui/src/a.ts": "import b from \"b\";\n\n/** a の説明。 */\n/** b の説明。 */\nexport const b = 1;\n"}, []string{"ui/src/a.ts:3"}},
		{"ファイルの説明と、宣言の説明", nil, map[string]string{"ui/src/a.ts": "/** ファイルの説明。 */\n/** b の説明。 */\nexport const b = 1;\n"}, nil},
		{"interface と、新しい実装", nil, map[string]string{"internal/core/port/a.go": port, "internal/adapter/a/x/x.go": "package x\n"}, []string{"internal/core/port/a.go:3"}},
		{"interface と、偽の実装", nil, map[string]string{"internal/core/port/a.go": port, "internal/adapter/a/fake/x.go": "package fake\n"}, nil},
		{"interface と、いまある実装", map[string]string{"internal/adapter/a/x/y.go": "package x\n"}, map[string]string{"internal/core/port/a.go": port, "internal/adapter/a/x/x.go": "package x\n"}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			src := t.TempDir()
			write := func(name, body string) {
				p := filepath.Join(src, name)
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			for name, body := range tt.old {
				write(name, body)
			}
			var files []diff.File
			for name, body := range tt.changed {
				write(name, body)
				f := diff.File{Name: name, New: true}
				for i, l := range strings.Split(strings.TrimSuffix(body, "\n"), "\n") {
					f.Added = append(f.Added, diff.Line{N: i + 1, Text: l})
				}
				files = append(files, f)
			}
			var got []string
			for _, n := range Check(src, files) {
				got = append(got, n.At)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("Check = %v、期待は %v", got, tt.want)
			}
			for i := range files {
				files[i].Added = nil
			}
			if n := strayComments(src, files); len(n) != 0 {
				t.Errorf("変えていない行を指しています: %v", n)
			}
		})
	}
}
