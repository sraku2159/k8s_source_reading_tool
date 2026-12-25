package main

import (
	"fmt"
	"maps"
	"strings"
	"testing"
)

func TestImpactGo(t *testing.T) {
	files := maps.Clone(module)
	files["internal/core/port/port.go"] += "\ntype GoalStore interface{ Get() Goal }\n\ntype Goal struct{ ID string }\n"
	files["internal/file/limit.go"] = "package file\n\nconst Limit = 10\n\nfunc helper() int { return Limit }\n"
	files["internal/core/usecase/goal.go"] = "package usecase\n\nimport (\n\t\"example.com/m/internal/core/port\"\n\t\"example.com/m/internal/file\"\n)\n\n" +
		"func Keep(g port.Goal) error {\n\tif file.Limit > 1 {\n\t\treturn file.Store{}.Save(g.ID)\n\t}\n\treturn nil\n}\n"
	files["internal/core/contract/store.go"] = "package contract\n\nimport \"example.com/m/internal/core/port\"\n\nfunc Test(s port.Store) { _ = s.Save(\"\") }\n"
	changed := map[string][]int{"internal/file/file.go": {8}, "internal/file/limit.go": {3}}
	ix, err := load(tree(t, files), changed)
	if err != nil {
		t.Fatal(err)
	}
	out := &sheet{limit: 10_000, seen: map[string]bool{}}
	ix.impact(changed, out)
	want := `
### Store.Save（変えた Store.Save）を使う場所
internal/core/usecase/u.go:5 Use| func Use(s port.Store) error { return s.Save("x") }

### 変えた宣言 Limit（internal/file/limit.go:3）を使う場所
internal/core/usecase/goal.go:9 ［保存した値］Keep| if file.Limit > 1 {
internal/file/limit.go:5 helper| func helper() int { return Limit }

### 変えた関数 Store.Save（internal/file/file.go:7）を使う場所
internal/core/usecase/goal.go:10 ［保存した値］Keep| return file.Store{}.Save(g.ID)
internal/file/open.go:3 Open| func Open() error { return Store{}.Save("") }
`
	if got := out.b.String(); got != want {
		t.Errorf("影響範囲:\n%s\n期待は\n%s", got, want)
	}
}

func TestImpactUI(t *testing.T) {
	files := maps.Clone(screen)
	files["internal/core/port/goal.go"] = "package port\n\ntype GoalStore interface{}\n"
	files["api/ui.proto"] = "message Trace {\n  // steps は、流れの順。\n  repeated Step step_list = 1;\n  string name = 2;\n}\n"
	files["ui/src/gen/trace_pb.ts"] = "export type Trace = Message<\"Trace\"> & {\n  stepList: string[];\n  name: string;\n};\n"
	files["ui/src/pages/look.ts"] = "export interface Look {\n  /** 大きさ。 */\n  size: number;\n  color: string;\n}\n"
	files["ui/src/pages/goal.ts"] = "import type { Goal, Trace } from \"../gen/trace_pb\";\n\nexport function inGoal(goal: Goal, trace: Trace) {\n  // trace.stepList を読む\n  return trace.stepList.length;\n}\n"
	files["ui/src/pages/list.ts"] = "import type { Trace } from \"../gen/trace_pb\";\nimport type { Look } from \"./look\";\n\n" +
		"export const count = (trace: Trace) => trace.stepList.length;\n\nexport const area = (look: Look) => look.size;\n\nexport const title = \"時刻の順に並べる\";\n"
	files["docs/a.md"] = "画面は、時刻の順に並べる。\n"
	patch := `diff --git a/api/ui.proto b/api/ui.proto
--- a/api/ui.proto
+++ b/api/ui.proto
@@ -2 +2 @@
-  // steps は、時刻の順に並べる。
+  // steps は、流れの順。
diff --git a/ui/src/pages/look.ts b/ui/src/pages/look.ts
--- a/ui/src/pages/look.ts
+++ b/ui/src/pages/look.ts
@@ -3 +3 @@
-  size: string;
+  size: number;
`
	out := &sheet{limit: 10_000, seen: map[string]bool{}}
	if err := packImpactUI(tree(t, files), patch, changedLines(patch), out); err != nil {
		t.Fatal(err)
	}
	want := `
### Trace.step_list（api/ui.proto:3 steps は、流れの順。）を使う場所
ui/src/pages/goal.ts:5 ［保存した値］inGoal| return trace.stepList.length;
ui/src/pages/list.ts:4 count| export const count = (trace: Trace) => trace.stepList.length;

### Look.size（ui/src/pages/look.ts:3 ）を使う場所
ui/src/pages/list.ts:6 area| export const area = (look: Look) => look.size;

### 差分が消した言い方「時刻の順に並べる」が残っている文
ui/src/pages/list.ts:8 | export const title = "時刻の順に並べる";
docs/a.md:1 | 画面は、時刻の順に並べる。

### 変えた宣言 ui/src/pages/look.ts Look を使う場所
ui/src/pages/Panel.tsx:8 Panel| export function Panel({ look }: { look: Look }) {
ui/src/pages/list.ts:6 area| export const area = (look: Look) => look.size;
`
	if got := out.b.String(); got != want {
		t.Errorf("影響範囲:\n%s\n期待は\n%s", got, want)
	}
}

// 1つの宣言の中の場所は1つにまとめ、保存した値を扱うものを先に、数の上限まで並べる。
func TestList(t *testing.T) {
	ps := []place{{file: "a", owner: "f", line: 1}, {file: "a", owner: "f", line: 2}}
	for i := range maxPlaces {
		ps = append(ps, place{file: "b", line: i, text: strings.Repeat("あ", maxLine+1)})
	}
	ps = append(ps, place{file: "c", owner: "g", line: 9, stored: true})
	out := &sheet{limit: 10_000, seen: map[string]bool{}}
	out.list("題", ps)
	got := strings.Split(strings.TrimSpace(out.b.String()), "\n")
	if len(got) != maxPlaces+2 || got[1] != "c:9 ［保存した値］g| " || got[2] != "a:1 f| " ||
		got[3] != fmt.Sprintf("b:0 | %s…", strings.Repeat("あ", maxLine)) || got[len(got)-1] != "（ほかに 2 か所）" {
		t.Errorf("list = %q", got)
	}
	// 上限で入らなかった項目は、数を書く。同じ項目をもう一度足しても数えない。
	out.list("題", ps)
	if out.noteOver(); out.over != 0 || strings.Contains(out.b.String(), "上限で") {
		t.Errorf("over = %d", out.over)
	}
	small := &sheet{limit: 10, seen: map[string]bool{}}
	small.list("題", ps)
	small.list("ほかの題", ps)
	if small.noteOver(); small.b.String() != "\n上限で入らなかった項目が、ほかに 2 個ある。\n" || small.b.Len() > maxOverNote {
		t.Errorf("上限を超えたとき: %q", small.b.String())
	}
}
