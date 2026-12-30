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
	files := []diff.File{
		change("internal/a/a.go", false, "func startRecorder() { resumeWatcher() }"),
		change("docs/experiments/0001-speed.md", true, "値は experiments/speed/ で測った。"),
		change("experiments/speed/results/b.txt", true, "2"),
	}
	s := Collect(src, files, files, "## 対応する受入条件\n\n- 「押すと1秒以内に始まる」\n", 10_000)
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

// 実験の記録を先に、上限の半分まで入れる。残りは、受入条件があればテストを、なければコードを多く入れる。
func TestPick(t *testing.T) {
	lines := func(word string) []string { return slices.Repeat([]string{word}, 100) }
	record := change("docs/experiments/0001-a.md", true, lines("record")...)
	code, test := change("cmd/a/a.go", true, lines("code")...), change("cmd/a/a_test.go", true, lines("test")...)
	files := []diff.File{code, test, record}
	const limit = 1_000
	count := func(acceptance bool) (int, int, int) {
		got, omitted := pick(files, files, acceptance, limit)
		if len(got) > limit || len(omitted) != 3 || omitted[0] != record.Name || !strings.HasPrefix(got, "+++ b/"+record.Name) {
			t.Errorf("%d バイト、入らないもの %v\n%s", len(got), omitted, got)
		}
		return strings.Count(got, "+record\n"), strings.Count(got, "+code\n"), strings.Count(got, "+test\n")
	}
	if r, c, u := count(false); r < 40 || c <= u || u == 0 {
		t.Errorf("受入条件なし: 記録 %d 行、コード %d 行、テスト %d 行", r, c, u)
	}
	if r, c, u := count(true); r < 40 || u <= c || c == 0 {
		t.Errorf("受入条件あり: 記録 %d 行、コード %d 行、テスト %d 行", r, c, u)
	}
	if got, omitted := pick(files, files, false, 10_000); len(omitted) != 0 || len(got) != len(code.Text)+len(test.Text)+len(record.Text) {
		t.Errorf("全部入るのに、減らしています: %v", omitted)
	}
}
