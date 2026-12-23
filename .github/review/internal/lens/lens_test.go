package lens

import (
	"slices"
	"strings"
	"testing"

	"kaidoku-review/internal/diff"
)

func TestSelect(t *testing.T) {
	change := func(name string, lines ...string) string {
		return "diff --git a/" + name + " b/" + name + "\n--- a/" + name + "\n+++ b/" + name + "\n@@ -1 +1 @@\n" + strings.Join(lines, "\n") + "\n"
	}
	const acceptance = "## 対応する受入条件\n\n- F1: 起動できる\n"
	repeat := func(l string, n int) []string { return slices.Repeat([]string{l}, n) }
	for _, tt := range []struct {
		name, diff string
		body       string
		want       []Lens
	}{
		{"空", "", "", nil},
		{"誤りの分岐が多い", change("internal/a/a.go", repeat("+\tif err != nil {", 10)...), "", []Lens{Failure}},
		{"下限に届かない", change("internal/a/a.go", repeat("+\tif err != nil {", 9)...), "", []Lens{Claims}},
		{"外の関数が多い", change("internal/a/a.go", repeat("+\tx := json.Marshal(v)", 8)...), "", []Lens{Contract}},
		{"両方", change("internal/a/a.go", repeat("+\tdefer os.Remove(p)", 10)...), "", []Lens{Failure}},
		{"消した行", change("internal/a/a.go", repeat("-\tif err != nil {", 10)...), "", []Lens{Claims}},
		{"コメント", change("internal/a/a.go", repeat("+\t// if err != nil", 10)...), "", []Lens{Claims}},
		{"テスト", change("internal/a/a_test.go", repeat("+\tif err != nil {", 10)...), "", []Lens{Claims}},
		{"偽の実装のあとの Go", change("internal/a/fake/a.go", repeat("+\tif err != nil {", 10)...) + change("internal/a/a.go", "+x"), "", []Lens{Claims}},
		{"画面のコード", change("ui/src/a.ts", "-const n = 1;", "+const n = 2;"), "", []Lens{UI}},
		{"画面の、値を表す文字列", change("ui/src/a.ts", `-if (s === "loaded") {`, `+if (s === "failed") {`), "", []Lens{UI}},
		{"画面で、消しただけのコード", change("ui/src/a.tsx", "-      <Alert />"), "", []Lens{UI}},
		{"画面の、文だけ", change("ui/src/a.tsx", `-  label="版"`, "-  <Text>読み込み 中</Text>", `+  label="バージョン"`, "+  <Text>", "+    読み込んでいます", "+  </Text>"), "", []Lens{Claims}},
		{"画面の、コメントだけ", change("ui/src/a.ts", "-/** 版。 */", "+/**", "+ * バージョン (x) => y", "+ */", "+// f()"), "", []Lens{Claims}},
		{"画面のテスト", change("ui/src/a.test.tsx", "+const n = 2;"), "", []Lens{Claims}},
		{"画面のテストの道具と、生成したコード", change("ui/src/testing/a.ts", "+const n = 2;") + change("ui/src/gen/a_pb.ts", "+const n = 2;"), "", []Lens{Claims}},
		{"画面の通しテストと設定", change("ui/e2e/tests/a.ts", "+const n = 2;") + change("ui/vite.config.ts", "+const n = 2;"), "", []Lens{Claims}},
		{"消した画面のファイル", "--- a/ui/src/a.ts\n+++ b/ui/src/a.ts\n@@ -1 +1 @@\n x\n--- a/ui/src/b.ts\n+++ /dev/null\n@@ -1 +0,0 @@\n-const n = 2;\n", "", nil},
		{"Go と画面", change("internal/a/a.go", repeat("+\tif err != nil {", 10)...) + change("ui/src/a.ts", "+const n = 2;"), "", []Lens{Failure, UI}},
		{"下限に比べて、外の関数が多い", change("internal/a/a.go", repeat("+\tif err != nil {", 11)...) + change("internal/b/b.go", repeat("+\tx := json.Marshal(v)", 10)...), "", []Lens{Contract}},
		{"Go と、受入条件", change("internal/a/a.go", repeat("+\tif err != nil {", 10)...), acceptance, []Lens{Failure, Claims}},
		{"Go と、受入条件なし", change("internal/a/a.go", repeat("+\tif err != nil {", 10)...), "## 対応する受入条件\n\nなし（不具合の修正）。\n", []Lens{Failure}},
		{"Go と画面と、受入条件", change("internal/a/a.go", repeat("+\tif err != nil {", 10)...) + change("ui/src/a.ts", "+const n = 2;"), acceptance, []Lens{Failure, UI}},
		{"Go と画面と、実験の記録", change("internal/a/a.go", repeat("+\tif err != nil {", 10)...) + change("ui/src/a.ts", "+const n = 2;") + change("docs/experiments/0001-a.md", "+測った"), "", []Lens{Failure, UI, Claims}},
		{"文書だけ", change("docs/a.md", "+文"), "", []Lens{Claims}},
		{"設定だけ", change(".github/workflows/ci.yml", "+x: 1"), "", []Lens{Claims}},
		{"lockfile だけ", change("ui/package-lock.json", "+{}"), "", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := Select(diff.Parse(tt.diff), tt.body); !slices.Equal(got, tt.want) {
				t.Errorf("Select = %v、期待は %v", got, tt.want)
			}
		})
	}
}

func TestVersionChangesWithTexts(t *testing.T) {
	if Version("a", "b") == Version("ab") || Version("a") != Version("a") {
		t.Error("指示の文とバージョンが対応していません")
	}
}
