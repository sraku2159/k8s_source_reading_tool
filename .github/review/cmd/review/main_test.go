package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"kaidoku-review/internal/diff"
	"kaidoku-review/internal/lens"
	"kaidoku-review/internal/record"
)

// newRepo は、base の上に change を重ねた、親が2つのマージの commit を HEAD にしたリポジトリを作る。
func newRepo(t *testing.T, base, change map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(files map[string]string) {
		for name, body := range files {
			p := filepath.Join(dir, name)
			if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(body), 0o644)); err != nil {
				t.Fatal(err)
			}
		}
	}
	git("init", "-q", "-b", "main")
	write(base)
	git("add", "-A")
	git("commit", "-q", "-m", "base")
	git("checkout", "-q", "-b", "change")
	write(change)
	if err := os.Symlink("/etc/passwd", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "-q", "-m", "change")
	git("checkout", "-q", "main")
	git("merge", "-q", "--no-ff", "-m", "merge", "change")
	return dir
}

// program は、sh のスクリプトを name という名前のプログラムにして PATH の先頭に置く。
func program(t *testing.T, name, script string) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return p
}

func outputs(t *testing.T) func(name string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "out")
	t.Setenv("GITHUB_OUTPUT", file)
	return func(name string) string {
		last := ""
		for l := range strings.SplitSeq(read(file), "\n") {
			if v, ok := strings.CutPrefix(l, name+"="); ok {
				last = v
			}
		}
		return last
	}
}

const pkgFile = "internal/a/a.go"

func failureChange() map[string]string {
	return map[string]string{pkgFile: "package a\n\nfunc F(err error) error {\n" + strings.Repeat("\tif err != nil {\n\t\treturn err\n\t}\n", 10) + "\treturn nil\n}\n"}
}

func TestPrepareAndAsk(t *testing.T) {
	repo := newRepo(t, map[string]string{"go.mod": "module m\n\ngo 1.27.4\n"}, failureChange())
	work := filepath.Join(t.TempDir(), "work")
	out := outputs(t)
	pack := program(t, "pack", "echo '### 約束 X internal/p/p.go:1'\n")
	if err := prepare(t.Context(), repo, work, pack, "abc", prText("題", "本文")); err != nil {
		t.Fatal(err)
	}
	if out("lenses") != "1" {
		t.Fatalf("lenses = %q", out("lenses"))
	}
	if info, err := os.Lstat(filepath.Join(work, "src", "link")); err == nil && info.Mode()&os.ModeSymlink != 0 {
		t.Error("ソースの外を指すシンボリックリンクが残っています")
	}
	if !strings.Contains(read(filepath.Join(work, "func.diff")), "+++ b/"+pkgFile) || !strings.Contains(read(filepath.Join(work, "pr.md")), "本文") {
		t.Error("モデルに渡すファイルが足りません")
	}

	finding := `[{"file":"src/internal/a/a.go:4","when":"w s3cret","result":"r","evidence":"` + "`func F(err error) error {`" + `","test":""}]`
	line, err := json.Marshal(map[string]any{"type": "result", "subtype": "success", "result": finding, "usage": map[string]int{"output_tokens": 7}})
	if err != nil {
		t.Fatal(err)
	}
	// 環境変数をほかに渡していないことも、フェイクの claude の中で確かめる。
	t.Setenv("GH_TOKEN", "x")
	ok := "cat > /dev/null\n[ -z \"$GH_TOKEN\" ] || exit 1\n[ \"$CLAUDE_CODE_OAUTH_TOKEN\" = s3cret ] || exit 1\n" +
		`echo '{"type":"system","subtype":"init","model":"m1"}'` + "\ncat <<'EOF'\n" + string(line) + "\nEOF\n"
	for _, tt := range []struct {
		name, script, wantError string
		findings                int
	}{
		{"指摘が1つ", ok, "", 1},
		{"始められない", "echo 起動できない >&2; exit 1\n", "始められませんでした", 0},
		{"途中で落ちた", `echo '{"type":"system","subtype":"init","model":"m1"}'` + "\nexit 1\n", "最後まで動きませんでした", 0},
		{"上限を超えた", `echo '{"type":"assistant","message":{"usage":{"input_tokens":70000}}}'` + "\nexec sleep 30\n", "トークンの上限", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			program(t, "claude", tt.script)
			if err := ask(t.Context(), work, "../../lens", claude{model: "sonnet", token: "s3cret"}); err != nil {
				t.Fatal(err)
			}
			r, err := record.Unpack(out("review"))
			if err != nil || len(r.Runs) != 1 || !slices.Equal(r.NotRun, []string{"contract", "ui", "claims"}) {
				t.Fatalf("review = %+v, %v", r, err)
			}
			run := r.Runs[0]
			if len(run.Findings) != tt.findings || (run.Error == "") != (tt.wantError == "") || !strings.Contains(run.Error, tt.wantError) {
				t.Fatalf("run = %+v", run)
			}
			if tt.findings == 1 {
				f := run.Findings[0]
				if f.File != "internal/a/a.go:4" || f.Check != record.Unconfirmed || !f.Grounded || strings.Contains(f.Detail.When, "s3cret") {
					t.Errorf("finding = %+v", f)
				}
				if r.Model != "m1" || !slices.Equal(run.Given, []string{pkgFile, "internal/p/p.go"}) {
					t.Errorf("model = %q、given = %v", r.Model, run.Given)
				}
			}
		})
	}
}

// Go と画面の両方を変えた PR では、視点ごとに、その言語の差分だけを渡す。
func TestPrepareAndAskUI(t *testing.T) {
	const page, test, helper = "ui/src/pages/a.tsx", "ui/src/pages/a.test.tsx", "ui/src/testing/f.ts"
	change := failureChange()
	change[page], change[test], change[helper] = "export const A = () => null;\n", "it();\n", "export const f = 1;\n"
	repo := newRepo(t, map[string]string{"go.mod": "module m\n\ngo 1.27.4\n"}, change)
	work := filepath.Join(t.TempDir(), "work")
	out := outputs(t)
	// フェイクの pack は、渡された差分のファイルの名前をコピーする。
	pack := program(t, "pack", `echo "### 使う側 ui/src/b.tsx:1 B"; grep '^+++' "$2"`+"\n")
	if err := prepare(t.Context(), repo, work, pack, "abc", ""); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"func.diff": pkgFile, "failure.md": pkgFile, "ui.diff": page, "ui.md": page} {
		s := read(filepath.Join(work, name))
		if strings.Count(s, "+++ b/") != 1 || !strings.Contains(s, "+++ b/"+want) {
			t.Errorf("%s:\n%s", name, s)
		}
	}
	// 影響範囲は、ほかのファイルも含む、全部の差分から集める。
	for _, name := range []string{"impact-failure.md", "impact-ui.md"} {
		if s := read(filepath.Join(work, name)); !strings.Contains(s, "+++ b/"+pkgFile) || !strings.Contains(s, "+++ b/"+test) {
			t.Errorf("%s:\n%s", name, s)
		}
	}
	program(t, "claude", `grep -q "vitest のテスト" && x=u || x=g
echo "{\"type\":\"result\",\"subtype\":\"success\",\"result\":\"[{\\\"when\\\":\\\"$x\\\",\\\"result\\\":\\\"r\\\"}]\"}"`+"\n")
	if err := ask(t.Context(), work, "../../lens", claude{}); err != nil {
		t.Fatal(err)
	}
	r, err := record.Unpack(out("review"))
	if err != nil || len(r.Runs) != 2 || len(r.Runs[0].Findings) != 1 || len(r.Runs[1].Findings) != 1 {
		t.Fatalf("review = %+v, %v", r, err)
	}
	if goWhen, uiWhen := r.Runs[0].Findings[0].Detail.When, r.Runs[1].Findings[0].Detail.When; goWhen != "g" || uiWhen != "u" {
		t.Errorf("頼んだテストの種類 = %s、%s", goWhen, uiWhen)
	}
	if got := r.Runs[1].Given; !slices.Equal(got, []string{"ui/src/b.tsx", page}) {
		t.Errorf("given = %v", got)
	}
}

// 画面と一緒に、下限に届かない Go を変えた PR では、Go を見ていないことを記録に残す。
func TestPrepareUnreadGo(t *testing.T) {
	repo := newRepo(t, map[string]string{"go.mod": "module m\n\ngo 1.27.4\n"}, map[string]string{pkgFile: "package a\n\n// A は 1。\nconst A = 1\n", "ui/src/a.ts": "export const a = 1;\n", "docs/a.md": "文\n"})
	work := filepath.Join(t.TempDir(), "work")
	out := outputs(t)
	if err := prepare(t.Context(), repo, work, program(t, "pack", "true\n"), "abc", ""); err != nil {
		t.Fatal(err)
	}
	program(t, "claude", `echo '{"type":"result","subtype":"success","result":"[]"}'`+"\n")
	if err := ask(t.Context(), work, "../../lens", claude{}); err != nil {
		t.Fatal(err)
	}
	r, err := record.Unpack(out("review"))
	if err != nil || len(r.Runs) != 1 || r.UnreadGo != 2 || r.Unseen != 1 || r.Runs[0].Coverage != (diff.Coverage{Files: 1, Lines: 1, Given: 1}) {
		t.Errorf("review = %+v, %v", r, err)
	}
}

func TestPrepareWithoutLens(t *testing.T) {
	repo := newRepo(t, map[string]string{"go.mod": "module m\n"}, map[string]string{"go.sum": "a\n"})
	work := filepath.Join(t.TempDir(), "work")
	out := outputs(t)
	if err := prepare(t.Context(), repo, work, "/nonexistent", "abc", ""); err != nil {
		t.Fatal(err)
	}
	if err := ask(t.Context(), work, "../../lens", claude{}); err != nil {
		t.Fatal(err)
	}
	r, err := record.Unpack(out("review"))
	if err != nil || len(r.Runs) != 0 || len(r.NotRun) != len(lens.All) || out("tests") != "0" {
		t.Errorf("review = %+v, %v", r, err)
	}
}

// 文だけを変えた PR では、根拠の視点だけを動かし、決まりの文と差分の行の両方のコピーがあるものだけを残す。機械の検査の結果も渡す。
func TestPrepareAndAskClaims(t *testing.T) {
	repo := newRepo(t, map[string]string{"go.mod": "module m\n", "docs/development/b.md": "起動は `newThing` が行うと書いてある。\n"},
		map[string]string{"docs/a.md": "newThing はもう起動しないと決めた。\n[なくなった文書](c.md)\n"})
	work := filepath.Join(t.TempDir(), "work")
	out := outputs(t)
	if err := prepare(t.Context(), repo, work, "/nonexistent", "abc", prText("題", "本文に書いた、確かめた手順の行")); err != nil {
		t.Fatal(err)
	}
	const changed, old = "`newThing はもう起動しないと決めた。`", "`起動は newThing が行うと書いてある。`"
	finding := func(rule, evidence string) map[string]string {
		return map[string]string{"file": "docs/a.md:1", "when": "w", "result": "r", "rule": rule, "evidence": evidence}
	}
	list, err := json.Marshal([]map[string]string{
		finding(old, changed),
		finding(old, "`+newThing はもう起動しないと決めた。`"),
		finding(old, "`本文に書いた、確かめた手順の行`"),
		finding("`どこにも書いていない決まりの文`", changed),
		finding(old, "`差分にはどこにもない行の写し`"),
		finding(old, old), // 差分の行でなく、文書の行
	})
	if err != nil {
		t.Fatal(err)
	}
	line, err := json.Marshal(map[string]any{"type": "result", "subtype": "success", "result": string(list)})
	if err != nil {
		t.Fatal(err)
	}
	program(t, "claude", "grep -q 'vitest\\|Go のテスト' && exit 1\ncat <<'EOF'\n"+string(line)+"\nEOF\n")
	if err := ask(t.Context(), work, "../../lens", claude{}); err != nil {
		t.Fatal(err)
	}
	r, err := record.Unpack(out("review"))
	if err != nil || len(r.Runs) != 1 || r.Runs[0].Lens != lens.Claims.ID || r.Runs[0].Error != "" {
		t.Fatalf("review = %+v, %v", r, err)
	}
	var got []string
	for _, f := range r.Runs[0].Findings {
		got = append(got, f.Check)
	}
	if want := []string{record.Quoted, record.Quoted, record.Quoted, record.Ungrounded, record.Ungrounded, record.Ungrounded}; !slices.Equal(got, want) {
		t.Errorf("確かめた結果 = %q、期待は %q", got, want)
	}
	if out("tests") != "0" || len(r.Notes) != 1 || r.Notes[0].At != "docs/a.md:2" {
		t.Errorf("tests = %s、notes = %+v", out("tests"), r.Notes)
	}
}

// 上限を超える差分は、関係の深いファイルから入れ、全部は渡さなかったファイルを数える。
func TestPrepareOmits(t *testing.T) {
	change := failureChange()
	big := "package b\n\nfunc G() {\n" + strings.Repeat("\tprintln(\"埋める行\")\n", 2_000) + "}\n"
	change["internal/aa/aa.go"] = big
	repo := newRepo(t, map[string]string{"go.mod": "module m\n\ngo 1.27.4\n"}, change)
	work := filepath.Join(t.TempDir(), "work")
	out := outputs(t)
	if err := prepare(t.Context(), repo, work, program(t, "pack", "true\n"), "abc", ""); err != nil {
		t.Fatal(err)
	}
	d := read(filepath.Join(work, "func.diff"))
	if !strings.Contains(d, "+++ b/"+pkgFile) || !strings.Contains(d, "+++ b/internal/aa/aa.go") || !strings.HasSuffix(d, "ファイル: internal/aa/aa.go\n") || len(d) > limits[lens.Failure].diff {
		t.Errorf("差分は %d バイト:\n%.300s", len(d), d)
	}
	program(t, "claude", `echo '{"type":"result","subtype":"success","result":"[]"}'`+"\n")
	if err := ask(t.Context(), work, "../../lens", claude{}); err != nil {
		t.Fatal(err)
	}
	if r, err := record.Unpack(out("review")); err != nil || r.Runs[0].Omitted != 1 || r.Runs[0].Coverage.Lines != 35+2_004 || r.Runs[0].Coverage.Missing != 0 || r.Runs[0].Coverage.Given >= 1_000 || r.UnreadGo != 0 {
		t.Errorf("review = %+v, %v", r, err)
	}
}

// 変えた行は全部のファイルから入れ、残りで、関係の深いファイルから、変えた関数の全体に替える。
func TestFit(t *testing.T) {
	part := func(name string, n int, line string) diff.File {
		text := "diff --git a/" + name + " b/" + name + "\n--- a/" + name + "\n+++ b/" + name + "\n@@ -1 +1 @@\n" + strings.Repeat(" まわりの行\n", n) + "+" + line + "\n"
		return diff.Parse(text)[0]
	}
	lines := []diff.File{part("a/a.go", 0, "x := 1"), part("b/b.go", 0, "defer f.Close()")}
	whole := []diff.File{part("a/a.go", 50, "x := 1"), part("b/b.go", 50, "defer f.Close()")}
	got, omitted := fit(lens.Failure, whole, lines, len(lines[0].Text)+len(whole[1].Text))
	if got != lines[0].Text+whole[1].Text || len(omitted) != 0 {
		t.Errorf("omitted = %q\n%s", omitted, got)
	}
	for limit := 100; limit < 400; limit++ {
		if got, _ := fit(lens.Failure, whole, lines, limit); len(got) > limit {
			t.Fatalf("上限 %d を %d バイト超えています:\n%s", limit, len(got)-limit, got)
		}
	}
}

func TestOmittedNote(t *testing.T) {
	names := slices.Repeat([]string{"a.go"}, maxOmitted+2)
	if got := omittedNote(names); strings.Count(got, "a.go") != maxOmitted || !strings.HasSuffix(got, "、ほか 2 個\n") {
		t.Errorf("omittedNote = %q", got)
	}
}

// fakeGitHub は、path の前方一致で応答を返し、送ったものを覚える。
type fakeGitHub struct {
	get  map[string]any
	sent map[string]string // path から本文
}

func (g *fakeGitHub) call(method, path string, in any) ([]byte, error) {
	if method == "POST" {
		g.sent[path] = in.(map[string]string)["body"]
		return []byte("{}"), nil
	}
	if strings.Contains(path, "&page=1") {
		for p, v := range g.get {
			if strings.HasPrefix(path, p) {
				return json.Marshal(v)
			}
		}
	}
	return []byte("[]"), nil
}

func botComment(pr string, r record.Review) map[string]any {
	return map[string]any{"body": record.Comment(record.Settle(r), 0), "issue_url": "https://x/issues/" + pr, "user": map[string]string{"login": bot}}
}

func TestPublish(t *testing.T) {
	r := record.Review{Commit: "abc", Runs: []record.Run{{Lens: "failure", Findings: []record.Finding{{Check: "再現"}}}}}
	packed, err := record.Pack(r)
	if err != nil {
		t.Fatal(err)
	}
	g := &fakeGitHub{sent: map[string]string{}}
	if err := publish(g.call, "o/r", "5", "abc", packed); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(g.sent["repos/o/r/issues/5/comments"], "指摘 1件") || len(g.sent) != 1 {
		t.Errorf("送ったもの = %v", g.sent)
	}
	// 見直しの Issue は、開いているあいだだけ、コメントに番号を書く。
	for state, want := range map[string]bool{"open": true, "closed": false} {
		g = &fakeGitHub{sent: map[string]string{}, get: map[string]any{"repos/o/r/issues?": []map[string]any{{"number": 12, "state": state, "body": record.TuningMark}}}}
		if err := publish(g.call, "o/r", "5", "abc", packed); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(g.sent["repos/o/r/issues/5/comments"], "見直しの Issue #12"); got != want {
			t.Errorf("見直しの Issue が %s のとき、番号を書いた = %v", state, got)
		}
	}
	// 見直しの Issue を読めなくても、レビューの結果は書く。
	g = &fakeGitHub{sent: map[string]string{}}
	broken := func(method, path string, in any) ([]byte, error) {
		if method == "GET" {
			return nil, errors.New("読めない")
		}
		return g.call(method, path, in)
	}
	if err := publish(broken, "o/r", "5", "abc", packed); err != nil || !strings.Contains(g.sent["repos/o/r/issues/5/comments"], "指摘 1件") {
		t.Errorf("送ったもの = %v, %v", g.sent, err)
	}
	// 結果が届かなければ、終わっていないと書き、失敗にする。
	g = &fakeGitHub{sent: map[string]string{}}
	if err := publish(g.call, "o/r", "5", "abc", ""); err == nil {
		t.Error("終わっていないのに、成功にしています")
	}
	if c := g.sent["repos/o/r/issues/5/comments"]; !strings.Contains(c, "終わっていません") || strings.Contains(c, "指摘なし") {
		t.Errorf("コメント = %s", c)
	}
}

func TestTune(t *testing.T) {
	r := record.Review{Commit: "abc", Runs: []record.Run{{Lens: "failure", Given: []string{pkgFile}, Findings: []record.Finding{{Check: "再現"}, {Check: "再現"}, {Check: "再現"}, {Check: "再現"}}}}}
	person := func(pr, association, body string) map[string]any {
		return map[string]any{"body": body, "issue_url": "https://x/issues/" + pr, "author_association": association, "user": map[string]string{"login": "someone"}}
	}
	fixes := func(n int, body string) []map[string]any {
		var out []map[string]any
		for i := range n {
			out = append(out, map[string]any{"number": 100 + i, "merged_at": "2026-12-24T00:00:00Z", "updated_at": "2026-12-24T00:00:00Z", "body": body})
		}
		return out
	}
	const mistakes = "F1: 誤り\nF2: 誤り\nF3: 誤り\nF4: 誤り"
	const comments, pulls, issues = "repos/o/r/issues/comments?", "repos/o/r/pulls?", "repos/o/r/issues?"
	open := []map[string]any{{"state": "open", "body": record.TuningMark, "created_at": "2026-12-23T00:00:00Z"}}
	closed := []map[string]any{{"state": "closed", "body": record.TuningMark, "created_at": "2026-12-25T00:00:00Z"}}
	for _, tt := range []struct {
		name string
		get  map[string]any
		want string
	}{
		{"何もない", nil, ""},
		{"見逃し10件", map[string]any{comments: []any{botComment("7", r)}, pulls: fixes(10, "元の PR: #7"), "repos/o/r/pulls/100/files": []map[string]string{{"filename": pkgFile}}}, "| #7 | #100 | 渡したのに気づかなかった |"},
		{"記録のない見逃し", map[string]any{pulls: fixes(10, "元の PR: #7")}, ""},
		{"前の見直しより前の見逃し", map[string]any{issues: closed, comments: []any{botComment("7", r)}, pulls: fixes(10, "元の PR: #7")}, ""},
		{"見直しが開いている", map[string]any{issues: open, comments: []any{botComment("7", r)}, pulls: fixes(10, "元の PR: #7")}, ""},
		{"誤り4件", map[string]any{comments: []any{person("7", "OWNER", mistakes), botComment("7", r)}}, "誤りが 4 件"},
		{"開き直したあとのレビューに指摘がない", map[string]any{comments: []any{botComment("7", record.Review{Commit: "def"}), person("7", "OWNER", mistakes), botComment("7", r)}}, "誤りが 4 件"},
		{"開き直したあとのレビューへの結果", map[string]any{comments: []any{person("7", "OWNER", mistakes), botComment("7", record.Review{Commit: "def"}), botComment("7", r)}}, ""},
		{"書き込めない人の結果", map[string]any{comments: []any{person("7", "NONE", mistakes), botComment("7", r)}}, ""},
		{"偽の記録", map[string]any{comments: []any{person("7", "OWNER", mistakes), person("7", "NONE", record.Comment(record.Settle(r), 0))}}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := &fakeGitHub{get: tt.get, sent: map[string]string{}}
			last, err := lastTuning(g.call, "o/r")
			if err == nil {
				err = tune(g.call, "o/r", last)
			}
			if err != nil {
				t.Fatal(err)
			}
			body, made := g.sent["repos/o/r/issues"]
			if made != (tt.want != "") || !strings.Contains(body, tt.want) {
				t.Errorf("Issue = %v\n%s", made, body)
			}
		})
	}
}
