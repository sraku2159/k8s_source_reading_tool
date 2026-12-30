package diff

import (
	"slices"
	"strings"
	"testing"
)

// 変えた行は全部のファイルから入れ、残りで、点の高いファイルから、まわりの行も含む差分に替える。
func TestFit(t *testing.T) {
	part := func(name string, n int, line string) File {
		return Parse(file(name, false, "@@ -1 +1 @@\n"+strings.Repeat(" まわりの行\n", n)+"+"+line+"\n"))[0]
	}
	score := func(f File) int { return strings.Count(f.Added[0].Text, "大事") }
	lines := []File{part("a/a.go", 0, "ふつう"), part("b/b.go", 0, "大事")}
	whole := []File{part("a/a.go", 50, "ふつう"), part("b/b.go", 50, "大事")}
	got, omitted := Fit(whole, lines, len(lines[0].Text)+len(whole[1].Text), score)
	if got != lines[0].Text+whole[1].Text || len(omitted) != 0 {
		t.Errorf("omitted = %q\n%s", omitted, got)
	}
	for limit := 100; limit < 400; limit++ {
		if got, _ := Fit(whole, lines, limit, score); len(got) > limit {
			t.Fatalf("上限 %d を %d バイト超えています:\n%s", limit, len(got)-limit, got)
		}
	}
}

// 全部は入らないファイルの名前は、1行も入らなかったものから書く。
func TestFitNamesMissingFirst(t *testing.T) {
	short := strings.Repeat("+短い\n", 40)
	lines := Parse(file("part.md", false, "@@ -1 +1,40 @@\n"+short) + file("none.md", false, "@@ -1 +1 @@\n+"+strings.Repeat("長い", 400)+"\n"))
	got, omitted := Fit(lines, lines, 500, func(File) int { return 0 })
	if !slices.Equal(omitted, []string{"none.md", "part.md"}) || !strings.HasSuffix(got, "\n# 全部は入りきらなかったファイル: none.md、part.md\n") ||
		!strings.Contains(got, "+短い\n") || strings.Contains(got, "長い") {
		t.Errorf("omitted = %q\n%s", omitted, got)
	}
}

func TestOmittedNote(t *testing.T) {
	names := slices.Repeat([]string{"a.go"}, maxOmitted+2)
	if got := omittedNote(names); strings.Count(got, "a.go") != maxOmitted || !strings.HasSuffix(got, "、ほか 2 個\n") {
		t.Errorf("omittedNote = %q", got)
	}
}
