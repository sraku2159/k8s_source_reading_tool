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
		{"UI", diff("ui/src/a.ts", repeat("+ defer defer defer", 10)...), nil},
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
