package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestClassifyUI(t *testing.T) {
	result := func(assertions string) string {
		return "log\n" + uiReport + "\n" + `{"testResults":[{"message":"","assertionResults":[` + assertions + `]}]}`
	}
	const (
		ok      = `{"title":"準備","status":"passed","failureMessages":[]}`
		differs = `{"title":"A","status":"failed","failureMessages":["AssertionError: expected 1 to be 2\n    at /src/ui/a.ts:1:1"]}`
		missing = `{"title":"B","status":"failed","failureMessages":["TestingLibraryElementError: Unable to find an element with the text: 失敗\n\nIgnored nodes: comments\n<body>"]}`
		crashed = `{"title":"C","status":"failed","failureMessages":["Error: @mantine/core: MantineProvider was not found in component tree\n    at x"]}`
		skipped = `{"title":"D","status":"skipped","failureMessages":[]}`
	)
	for _, tt := range []struct {
		name string
		code int
		out  string
		want Outcome
		text string
	}{
		{"期待と違う", 1, result(ok + "," + differs), Failed, "A\nAssertionError: expected 1 to be 2"},
		{"出るはずの文がない", 1, result(ok + "," + missing), Failed, "B\nTestingLibraryElementError: Unable to find an element with the text: 失敗"},
		{"準備が正しいか分からない", 1, result(differs), NotRunnable, "準備が正しいか"},
		{"準備の誤り", 1, result(ok + "," + crashed), NotRunnable, "MantineProvider"},
		{"準備の誤りと、期待との違い", 1, result(ok + "," + differs + "," + crashed), NotRunnable, "MantineProvider"},
		{"通った", 0, result(ok), Passed, ""},
		{"飛ばした", 0, result(skipped), NotRunnable, "飛ばされました"},
		{"import の誤り", 1, uiReport + "\n" + `{"testResults":[{"message":"Failed to resolve import","assertionResults":[]}]}`, NotRunnable, "Failed to resolve"},
		{"型の誤り", exitBuild, "src/zzReview.test.tsx(3,1): error TS2304: Cannot find name 'x'.\n", NotBuilt, "TS2304"},
		{"結果がない", 1, "Error: out of memory\n" + uiReport + "\ncat: /tmp/report.json: No such file\n", NotRunnable, "out of memory"},
		{"docker の失敗", 125, "docker: Error response from daemon\n", NotRunnable, "daemon"},
	} {
		got, text := classifyUI(tt.code, tt.out)
		if got != tt.want || !strings.Contains(text, tt.text) || strings.Contains(text, "    at ") || strings.Contains(text, "<body>") {
			t.Errorf("%s: %s %q、期待は %s %q", tt.name, got, text, tt.want, tt.text)
		}
	}
}

// 本物のコンテナで、npm のパッケージを入れ、リポジトリの画面のコードのテストを動かす。テストから、秘密の値、ネットワーク、ソースの
// 書き換えに手が届かないことも確かめる。Docker とネットワークが要るので、REVIEW_SANDBOX_NODE_IMAGE（例: node:26.13.1-slim）を
// 渡したときだけ動かす。
func TestRunUIInContainer(t *testing.T) {
	image := os.Getenv("REVIEW_SANDBOX_NODE_IMAGE")
	if image == "" {
		t.Skip("REVIEW_SANDBOX_NODE_IMAGE がありません")
	}
	work := t.TempDir()
	for _, d := range []string{filepath.Dir(work), work} {
		if err := os.Chmod(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// 作業ツリーの ui を、そのままコピーする（node_modules はコピーしない）。
	if out, err := exec.Command("sh", "-c", `tar -C ../../../.. --exclude=node_modules -cf - ui | tar -C "$1" -xf - && chmod -R a+rX "$1"`, "sh", work).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "secret-value")
	t.Setenv("GH_TOKEN", "secret-value")
	r := Runner{Src: work, NodeImage: image}
	if err := r.InstallUI(t.Context()); err != nil {
		t.Fatal(err)
	}
	const isolated = `// ui/src/a.test.ts
import { readFileSync, writeFileSync } from "node:fs";
import { connect } from "node:net";
import { expect, it } from "vitest";

const env = (globalThis as unknown as { process: { env: Record<string, string>; getuid(): number } }).process;

it("秘密の値が見えない", () => {
  expect(JSON.stringify(env.env)).not.toContain("secret-value");
  expect(env.getuid()).not.toBe(0);
  expect(() => readFileSync("/var/run/docker.sock")).toThrow();
});
it("書けない", () => {
  for (const p of ["/src/ui/package.json", "/src/ui/node_modules/x", "/src/ui/src/main.tsx"]) {
    expect(() => writeFileSync(p, "x")).toThrow();
  }
});
it("外につながらない", async () => {
  const result = await new Promise((resolve) => {
    connect({ host: "1.1.1.1", port: 443, timeout: 1000 })
      .on("connect", () => resolve("つながった"))
      .on("timeout", () => resolve("時間切れ"))
      .on("error", () => resolve("誤り"));
  });
  expect(result).toBe("誤り");
});
`
	const head = `// ui/src/pages/overview/a.test.tsx
import { expect, it } from "vitest";
import { lastStartedVersion } from "./kubernetesVersion";

it("準備", () => expect(lastStartedVersion([])).toBe(""));
`
	for _, tt := range []struct {
		name, test string
		want       Outcome
	}{
		{"隔離", isolated, Passed},
		{"落ちる", head + `it("違う", () => expect(lastStartedVersion([])).toBe("v1"));`, Failed},
		{"型が合わない", head + `it("違う", () => expect(lastStartedVersion(1)).toBe("v1"));`, NotBuilt},
		{"準備の誤り", head + `it("違う", () => { throw new Error("Provider がありません"); });`, NotRunnable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got, out := r.Run(t.Context(), tt.test); got != tt.want {
				t.Errorf("%s、期待は %s\n%s", got, tt.want, out)
			}
		})
	}
}
