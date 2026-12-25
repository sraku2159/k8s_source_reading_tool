package diff

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func file(name string, isNew bool, hunks ...string) string {
	head := "diff --git a/" + name + " b/" + name + "\n"
	if isNew {
		head += "new file mode 100644\n"
	}
	return head + "--- a/" + name + "\n+++ b/" + name + "\n" + strings.Join(hunks, "")
}

func TestShare(t *testing.T) {
	long := func(n int, word string) string {
		return fmt.Sprintf("@@ -%d +%d,%d @@\n", n, n, 20) + strings.Repeat("+"+word+"\n", 20)
	}
	score := func(f File) int {
		n := 0
		for _, a := range f.Added {
			n += strings.Count(a.Text, "大事")
		}
		return n
	}
	files := Parse(file("small.go", false, "@@ -1 +1 @@\n-a\n+大事な b\n") + file("big.go", false, long(1, "ふつうの行"), long(50, "大事な行"), long(90, "ほかの行")) +
		file("new.go", true, "@@ -0,0 +1,4 @@\n+func a() {\n+}\n+func b() {\n+}\n"))
	total := 0
	for _, f := range files {
		total += len(f.Text)
	}
	parts, omitted := Share(files, total, score)
	for i, f := range files {
		if parts[i] != f.Text {
			t.Errorf("全部入るのに、%s を減らしています:\n%s", f.Name, parts[i])
		}
	}
	if len(omitted) != 0 {
		t.Errorf("omitted = %q", omitted)
	}

	parts, omitted = Share(files, 900, score)
	if n := len(strings.Join(parts, "")); n > 900 {
		t.Errorf("上限を超えています: %d", n)
	}
	if parts[0] != files[0].Text || parts[2] == "" || !slices.Equal(omitted, []string{"big.go"}) {
		t.Errorf("小さい変更が入っていません（omitted = %q）:\n%q", omitted, parts)
	}
	if !strings.Contains(parts[1], "大事な行") || strings.Contains(parts[1], "ふつうの行") {
		t.Errorf("点の高い変更を先に入れていません:\n%s", parts[1])
	}

	for limit := range total {
		if parts, _ := Share(files, limit, score); len(strings.Join(parts, "")) > limit {
			t.Fatalf("上限 %d を超えています", limit)
		}
	}
}

// 新しいファイルは、いちばん外側の宣言ごとに分け、行番号を付け直す。
func TestHunksOfNewFile(t *testing.T) {
	f := Parse(file("new.go", true, "@@ -0,0 +1,5 @@\n+package a\n+func a() {\n+}\n+func b() {\n+}\n"))[0]
	_, got := hunks(f)
	want := []string{"@@ -0,0 +1,3 @@\n+package a\n+func a() {\n+}\n", "@@ -0,0 +4,2 @@\n+func b() {\n+}\n"}
	if !slices.Equal(got, want) {
		t.Errorf("hunks = %q", got)
	}
}
