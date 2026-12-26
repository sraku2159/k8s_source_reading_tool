package diff

import (
	"slices"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	const text = `diff --git a/a.go b/a.go
index 1..2 100644
--- a/a.go
+++ b/a.go
@@ -3,3 +5,3 @@ func f() {
 x
--- y
+++ z
\ No newline at end of file
+w
@@ -9 +20,2 @@
 v
+u
diff --git a/old.go b/old.go
deleted file mode 100644
--- a/old.go
+++ /dev/null
@@ -1 +0,0 @@
-package old
diff --git a/new.go b/new.go
new file mode 100644
--- /dev/null
+++ b/new.go
@@ -0,0 +1 @@
+package new
`
	got := Parse(text)
	if len(got) != 2 || got[0].Name != "a.go" || got[0].New || got[1].Name != "new.go" || !got[1].New {
		t.Fatalf("Parse = %+v", got)
	}
	if want := []Line{{6, "++ z"}, {7, "w"}, {21, "u"}}; !slices.Equal(got[0].Added, want) {
		t.Errorf("足した行 = %v、期待は %v", got[0].Added, want)
	}
	if want := []string{"-- y"}; !slices.Equal(got[0].Removed, want) {
		t.Errorf("消した行 = %q、期待は %q", got[0].Removed, want)
	}
	// git の見出しは、名前の1行に縮める。
	if want := "+++ b/new.go\n@@ -0,0 +1 @@\n+package new\n"; got[1].Text != want {
		t.Errorf("Text = %q、期待は %q", got[1].Text, want)
	}
	renamed := Parse("diff --git a/a.go b/b.go\nsimilarity index 90%\nrename from a.go\nrename to b.go\n--- a/a.go\n+++ b/b.go\n@@ -1 +1 @@\n-a\n+b\n")
	if want := "+++ b/b.go （前の名前: a.go）\n@@ -1 +1 @@\n-a\n+b\n"; len(renamed) != 1 || renamed[0].Name != "b.go" || renamed[0].Text != want {
		t.Errorf("名前を変えたファイル = %+v", renamed)
	}
	if len(Parse("")) != 0 {
		t.Error("空の差分にファイルがあります")
	}
}

func TestCover(t *testing.T) {
	files := Parse(file("a.go", false, "@@ -1,2 +1,2 @@\n-a\n+b\n x\n", "@@ -9 +9,2 @@\n y\n+c\n") + file("b.go", false, "@@ -1 +1 @@\n+d\n") +
		strings.Replace(file("d.go", false, "@@ -1 +1 @@\n+e\n"), "--- a/", "rename from c.go\n--- a/", 1))
	all := files[0].Text + files[1].Text + files[2].Text
	first, _, _ := strings.Cut(files[0].Text, "@@ -9")
	for _, tt := range []struct {
		name, text string
		want       Coverage
	}{
		{"全部", all, Coverage{Files: 3, Lines: 5, Given: 5}},
		{"1つ目は一部だけ、2つ目はなし", first + files[2].Text + "\n# 全部は入りきらなかったファイル: a.go、b.go\n", Coverage{Files: 3, Missing: 1, Lines: 5, Given: 3}},
		{"変えた行のない所だけ", "+++ b/a.go\n@@ -9 +9,2 @@\n y\n", Coverage{Files: 3, Missing: 3, Lines: 5}},
		{"なし", "", Coverage{Files: 3, Missing: 3, Lines: 5}},
	} {
		if got := Cover(files, tt.text); got != tt.want {
			t.Errorf("%s: %+v、期待は %+v", tt.name, got, tt.want)
		}
	}
}

func TestFit(t *testing.T) {
	files := Parse(`diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -1 +1 @@
+a
@@ -9 +9 @@
+bbbbbbbbbb
diff --git a/b.go b/b.go
--- a/b.go
+++ b/b.go
@@ -1 +1 @@
+c
`)
	all := files[0].Text + files[1].Text
	for _, tt := range []struct {
		name  string
		limit int
		want  string
		left  []string
	}{
		{"全部", len(all), all, nil},
		{"2つ目が入らない", len(files[0].Text), files[0].Text, []string{"b.go"}},
		{"1つ目の、はじめのまとまりまで", len(files[0].Text) - 1, strings.TrimSuffix(files[0].Text, "@@ -9 +9 @@\n+bbbbbbbbbb\n"), []string{"a.go", "b.go"}},
		{"何も入らない", 10, "", []string{"a.go", "b.go"}},
	} {
		if got, left := Fit(files, tt.limit); got != tt.want || !slices.Equal(left, tt.left) {
			t.Errorf("%s: %q、%v", tt.name, got, left)
		}
	}
}
