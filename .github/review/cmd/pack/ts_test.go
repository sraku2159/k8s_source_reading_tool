package main

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
)

var screen = map[string]string{
	"ui/src/gen/ui_pb.ts": "/** 状態。 */\nexport type State = Message<\"State\"> & {\n  detail: Detail[];\n};\n\nexport const StateSchema: GenMessage<State> = desc(1);\n\nexport type Detail = {\n  text: string;\n};\n",
	"ui/src/state/useState.ts": `import { StateSchema, type State } from "../gen/ui_pb";

// 状態を読む hook。
export function useState({
  id,
}: {
  id: string;
}): State {
  return create(StateSchema, { id });
}
`,
	"ui/src/pages/Panel.tsx": `import { useState as read } from "../state/useState";
import "./panel.css";
import type { Look } from "./look";

/** 変えない宣言。helper は、ここで使っている。 */
const other = 1;

export function Panel({ look }: { look: Look }) {
  const state = read({ id: helper("a") });
  return <p>{state.id}</p>;
}

function helper(s: string) {
  // useUnused はコメントの中だけ。
  return s;
}

export default function Extra() {
  return null;
}
`,
	"ui/src/pages/look.ts":       "export interface Look {\n  size: number;\n}\n",
	"ui/src/pages/Page.tsx":      "import Extra, { Panel } from \"./Panel\";\n\nexport function Page() {\n  return <Panel look={{ size: 1 }} />;\n}\n",
	"ui/src/routes.tsx":          "import { Panel } from \"./pages/Panel\";\n\nexport const routes = [Panel];\n",
	"ui/src/pages/look.test.ts":  "import { Panel } from \"./Panel\";\n",
	"ui/src/pages/Page.test.tsx": "import { Page } from \"./Page\";\n",
	"ui/src/pages/panel.css":     "p {}\n",
}

func TestPackUI(t *testing.T) {
	dir := t.TempDir()
	for name, body := range screen {
		p := filepath.Join(dir, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(body), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
	titles := regexp.MustCompile(`(?m)^### (.*)$`)
	pack := func(limit int, changed map[string][]int) []string {
		out := &sheet{lang: "tsx", limit: limit, seen: map[string]bool{}}
		if err := packUI(dir, changed, out); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, m := range titles.FindAllStringSubmatch(out.b.String(), -1) {
			got = append(got, m[1])
		}
		return got
	}
	want := []string{
		"テストの見本 ui/src/pages/Page.test.tsx:1",
		"テストの見本 ui/src/pages/look.test.ts:1",
		"使っている hook ui/src/state/useState.ts:4 useState",
		"使う側 ui/src/pages/Page.tsx:3 Page",
		"使っているもの ui/src/pages/look.ts:1 Look",
		"使っているもの ui/src/pages/Panel.tsx:13 helper",
		"API の型 ui/src/gen/ui_pb.ts:2 State",
	}
	if got := pack(10_000, map[string][]int{"ui/src/pages/Panel.tsx": {9}}); !slices.Equal(got, want) {
		t.Errorf("Panel を変えた:\n%q\n期待は\n%q", got, want)
	}
	if got := pack(10_000, map[string][]int{"ui/src/state/useState.ts": {4}}); !slices.Contains(got, "API の型 ui/src/gen/ui_pb.ts:2 State") ||
		!slices.Contains(got, "API の型 ui/src/gen/ui_pb.ts:8 Detail") || !slices.Contains(got, "使う側 ui/src/pages/Panel.tsx:8 Panel") {
		t.Errorf("hook を変えた: %q", got)
	}
	if got := pack(10_000, map[string][]int{"ui/src/gen/ui_pb.ts": {2}, "ui/src/pages/look.test.ts": {1}, "docs/a.md": {1}}); len(got) != 0 {
		t.Errorf("レビューしないファイルだけを変えた: %q", got)
	}
	if got := pack(10, map[string][]int{"ui/src/pages/Panel.tsx": {9}}); len(got) != 0 {
		t.Errorf("上限を超えています: %q", got)
	}
}
