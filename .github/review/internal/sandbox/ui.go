package sandbox

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// InstallUI は、画面のテストに要る npm のパッケージを、package-lock.json のとおりに Src の ui/node_modules へ入れる。
//
// ネットワークの要るこの手順だけは、テストと別のコンテナで動かす。パッケージのインストールのスクリプトは動かさず、コンテナには
// ui のディレクトリだけを見せて、環境変数もトークンも渡さない（PR の ui/.npmrc が npm の動きを変えられるため）。
func (r Runner) InstallUI(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", r.installArgs()...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("npm ci: %w: %s", err, tail(string(out), ""))
	}
	return nil
}

func (r Runner) installArgs() []string {
	return []string{"run", "--rm", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges",
		fmt.Sprintf("--user=%d:%d", os.Getuid(), os.Getgid()), "--tmpfs=/tmp:exec,size=2g", "--env=HOME=/tmp",
		"--volume=" + filepath.Join(r.Src, "ui") + ":/ui", "--workdir=/ui",
		r.NodeImage, "npm", "ci", "--ignore-scripts", "--no-audit", "--no-fund"}
}

// uiReport は、コンテナの出力の中で、vitest の結果（JSON）が始まる行。
const uiReport = "== review report"

// uiArgs は、画面のテスト file を動かす引数を返す。vitest は型を見ないので、先に tsc で、このファイルの型のエラーを見る。
func (r Runner) uiArgs(container, file string) []string {
	script := fmt.Sprintf(`cd /src/ui
node node_modules/typescript/bin/tsc -p tsconfig.json --incremental false --noUnusedLocals false --noUnusedParameters false >/tmp/types.txt
if grep -F "$1" /tmp/types.txt; then exit %d; fi
node node_modules/vitest/vitest.mjs run "$1" --configLoader runner --testTimeout 20000 --reporter=json --outputFile=/tmp/report.json >/tmp/log.txt 2>&1
code=$?
tail -c 4000 /tmp/log.txt
echo
echo "%s"
cat /tmp/report.json
exit $code`, exitBuild, uiReport)
	return append(r.isolate(container), "--env=CI=1", r.NodeImage, "sh", "-c", script, "sh", strings.TrimPrefix(file, "ui/"))
}

// report は、vitest の JSON の結果のうち、使うもの。
type report struct {
	TestResults []struct {
		Message          string `json:"message"`
		AssertionResults []struct {
			Title           string   `json:"title"`
			Status          string   `json:"status"`
			FailureMessages []string `json:"failureMessages"`
		} `json:"assertionResults"`
	} `json:"testResults"`
}

// expectation は、テストの期待と違ったときのエラー。これ以外のエラー（部品を包む Provider がない、フェイクの API の書き間違いなど）は、
// テストの準備のエラーと区別できない。
var expectation = regexp.MustCompile(`^(AssertionError|TestingLibraryElementError|Error: (expect\(|Unable to |Timed out in waitFor))`)

// classifyUI は、終了コードと出力から結果を決める。画面のテストは準備を誤りやすいので、期待と違って落ちたテストのほかに、
// 通ったテストが1つはあるときだけ「再現」とする。
func classifyUI(code int, out string) (Outcome, string) {
	if code == exitBuild {
		return NotBuilt, tail(out, "")
	}
	log, body, _ := strings.Cut(out, uiReport+"\n")
	var rep report
	if json.Unmarshal([]byte(body), &rep) != nil || len(rep.TestResults) == 0 {
		return NotRunnable, tail(log, "")
	}
	passed, failed := 0, []string{}
	other := ""
	for _, f := range rep.TestResults {
		if len(f.AssertionResults) == 0 {
			other = f.Message
		}
		for _, a := range f.AssertionResults {
			switch msg := strings.Join(a.FailureMessages, "\n"); {
			case a.Status == "passed":
				passed++
			case a.Status == "failed" && expectation.MatchString(msg):
				failed = append(failed, a.Title+"\n"+head(msg))
			case a.Status == "failed":
				other = a.Title + "\n" + head(msg)
			}
		}
	}
	switch {
	case other != "":
		return NotRunnable, "期待との違いではないエラーで止まりました。" + tail(other, "")
	case len(failed) > 0 && passed == 0:
		return NotRunnable, "通ったテストがなく、準備が正しいか分かりません。" + tail(strings.Join(failed, "\n"), "")
	case len(failed) > 0:
		return Failed, tail(strings.Join(failed, "\n"), "")
	case passed > 0:
		return Passed, ""
	default:
		return NotRunnable, "テストが飛ばされました"
	}
}

// head は、エラーの文から、呼び出しの履歴と、画面の全体のコピー（Testing Library が付ける）を除く。
func head(msg string) string {
	for _, end := range []string{"\n    at ", "\nIgnored nodes:"} {
		msg, _, _ = strings.Cut(msg, end)
	}
	return strings.TrimSpace(msg)
}
