package lens

import (
	"slices"
	"strings"
	"testing"
)

func TestSelect(t *testing.T) {
	diff := func(name string, lines ...string) string {
		return "diff --git a/" + name + " b/" + name + "\n--- a/" + name + "\n+++ b/" + name + "\n@@ -1 +1 @@\n" + strings.Join(lines, "\n") + "\n"
	}
	repeat := func(l string, n int) []string { return slices.Repeat([]string{l}, n) }
	for _, tt := range []struct {
		name, diff string
		want       []Lens
	}{
		{"空", "", nil},
		{"誤りの分岐が多い", diff("internal/a/a.go", repeat("+\tif err != nil {", 10)...), []Lens{Failure}},
		{"下限に届かない", diff("internal/a/a.go", repeat("+\tif err != nil {", 9)...), nil},
		{"外の関数が多い", diff("internal/a/a.go", repeat("+\tx := json.Marshal(v)", 8)...), []Lens{Contract}},
		{"両方", diff("internal/a/a.go", repeat("+\tdefer os.Remove(p)", 10)...), []Lens{Failure, Contract}},
		{"消した行", diff("internal/a/a.go", repeat("-\tif err != nil {", 10)...), nil},
		{"コメント", diff("internal/a/a.go", repeat("+\t// if err != nil", 10)...), nil},
		{"テスト", diff("internal/a/a_test.go", repeat("+\tif err != nil {", 10)...), nil},
		{"偽の実装のあとの Go", diff("internal/a/fake/a.go", repeat("+\tif err != nil {", 10)...) + diff("internal/a/a.go", "+x"), nil},
		{"画面のコード", diff("ui/src/a.ts", "-const n = 1;", "+const n = 2;"), []Lens{UI}},
		{"画面の、値を表す文字列", diff("ui/src/a.ts", `-if (s === "loaded") {`, `+if (s === "failed") {`), []Lens{UI}},
		{"画面で、消しただけのコード", diff("ui/src/a.tsx", "-      <Alert />"), []Lens{UI}},
		{"画面の、文だけ", diff("ui/src/a.tsx", `-  label="版"`, "-  <Text>読み込み 中</Text>", `+  label="バージョン"`, "+  <Text>", "+    読み込んでいます", "+  </Text>"), nil},
		{"画面の、コメントだけ", diff("ui/src/a.ts", "-/** 版。 */", "+/**", "+ * バージョン (x) => y", "+ */", "+// f()"), nil},
		{"画面のテスト", diff("ui/src/a.test.tsx", "+const n = 2;"), nil},
		{"画面のテストの道具と、生成したコード", diff("ui/src/testing/a.ts", "+const n = 2;") + diff("ui/src/gen/a_pb.ts", "+const n = 2;"), nil},
		{"画面の通しテストと設定", diff("ui/e2e/tests/a.ts", "+const n = 2;") + diff("ui/vite.config.ts", "+const n = 2;"), nil},
		{"消した画面のファイル", "--- a/ui/src/a.ts\n+++ b/ui/src/a.ts\n@@ -1 +1 @@\n x\n--- a/ui/src/b.ts\n+++ /dev/null\n@@ -1 +0,0 @@\n-const n = 2;\n", nil},
		{"Go と画面", diff("internal/a/a.go", repeat("+\tif err != nil {", 10)...) + diff("ui/src/a.ts", "+const n = 2;"), []Lens{Failure, UI}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := Select(tt.diff); !slices.Equal(got, tt.want) {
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
