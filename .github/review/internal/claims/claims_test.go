package claims

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"kaidoku-review/internal/diff"
)

// いまのリポジトリの文書から、抜き出す決まりがすべて見つかること。文書の文を変えたら、Clauses も直す。
func TestClausesAreInTheDocuments(t *testing.T) {
	if m := Missing("../../../.."); len(m) > 0 {
		t.Errorf("見つからない決まり:\n%s", strings.Join(m, "\n"))
	}
}

func TestAcceptance(t *testing.T) {
	section := func(s string) string {
		return "## 概要\n\nx\n\n## 対応する受入条件\n\n" + s + "\n\n## テスト\n\ny\n"
	}
	for _, tt := range []struct{ name, body, want string }{
		{"節がない", "## 概要\n", ""},
		{"なし", section("なし（不具合の修正）。"), ""},
		{"箇条書きのなし", section("- なし"), ""},
		{"文を変えていない", section("要件の文は変えていない。"), ""},
		{"ひな形のまま", section("<!-- 受入条件の行を書く -->"), ""},
		{"ある", section("- F1: 起動できる"), "- F1: 起動できる"},
		{"改行が CRLF", strings.ReplaceAll(section("- F1: 起動できる"), "\n", "\r\n"), "- F1: 起動できる"},
	} {
		if got := Acceptance(tt.body); got != tt.want {
			t.Errorf("%s: %q、期待は %q", tt.name, got, tt.want)
		}
	}
}

func TestReadable(t *testing.T) {
	for name, want := range map[string]bool{
		"a.go": true, "docs/a.md": true, "Dockerfile": true, "experiments/a/run.sh": true,
		"internal/gen/a.pb.go": false, "ui/src/gen/a_pb.ts": false, "ui/package-lock.json": false, "go.sum": false,
		"experiments/a/results/x.json": false, "internal/a/testdata/x.go": false, "docs/a.png": false,
	} {
		if Readable(name) != want {
			t.Errorf("Readable(%s) = %v", name, !want)
		}
	}
}

func change(name string, isNew bool, added ...string) diff.File {
	f := diff.File{Name: name, New: isNew, Text: "+++ b/" + name + "\n@@ -0,0 +1 @@\n+" + strings.Join(added, "\n+") + "\n"}
	for i, a := range added {
		f.Added = append(f.Added, diff.Line{N: i + 1, Text: a})
	}
	return f
}

func source(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestCollect(t *testing.T) {
	src := source(t, map[string]string{
		"docs/requirements.md":            "| 機能 | 受入条件 |\n| 記録を始める | 押すと1秒以内に始まる |\n| 記録を消す | 確かめてから消す |\n",
		"docs/development/a.md":           "# 題\n\n`startRecorder` は resumeWatcher が呼ぶ。\n\n関係のない文である。\n",
		"experiments/speed/results/a.txt": "1\n",
		"experiments/speed/results/b.txt": "2\n",
		"experiments/other/results/c.txt": "3\n",
	})
	s := Collect(src, []diff.File{
		change("internal/a/a.go", false, "func startRecorder() { resumeWatcher() }"),
		change("docs/experiments/0001-speed.md", true, "値は experiments/speed/ で測った。"),
		change("experiments/speed/results/b.txt", true, "2"),
	}, "## 対応する受入条件\n\n- 「押すと1秒以内に始まる」\n", 10_000)
	for _, want := range []string{
		"docs/requirements.md:2 `| 記録を始める", "docs/development/a.md:3 `startRecorder は resumeWatcher が呼ぶ。`",
		"src/experiments/speed/results/b.txt（この PR が変えた）", "src/experiments/speed/results/（2 ファイル）",
	} {
		if !strings.Contains(s.Rules, want) {
			t.Errorf("%q がありません:\n%s", want, s.Rules)
		}
	}
	for _, no := range []string{"記録を消す", "関係のない文", "experiments/other"} {
		if strings.Contains(s.Rules, no) {
			t.Errorf("%q が入っています:\n%s", no, s.Rules)
		}
	}
	if len(s.Omitted) != 0 || strings.Contains(s.Diff, "results/b.txt") || strings.Index(s.Diff, "docs/experiments/") > strings.Index(s.Diff, "internal/a/a.go") {
		t.Errorf("差分（入らないもの %v）:\n%s", s.Omitted, s.Diff)
	}
}

// 受入条件があれば、上限の半分までをテストに使う。なければ、コードを先に入れる。
func TestPick(t *testing.T) {
	code, test := change("internal/a/a.go", true, strings.Repeat("x", 200)), change("internal/a/a_test.go", true, strings.Repeat("y", 100))
	files := []diff.File{code, test}
	limit := len(code.Text) + 10
	if got, omitted := pick(files, true, 2*len(test.Text)); !strings.Contains(got, "a_test.go") || !slices.Equal(omitted, []string{code.Name}) {
		t.Errorf("受入条件あり: 入らないもの %v\n%s", omitted, got)
	}
	if got, omitted := pick(files, false, limit); got != code.Text || !slices.Equal(omitted, []string{test.Name}) {
		t.Errorf("受入条件なし: 入らないもの %v\n%s", omitted, got)
	}
}
