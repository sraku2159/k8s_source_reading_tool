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
	if len(Parse("")) != 0 {
		t.Error("空の差分にファイルがあります")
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
