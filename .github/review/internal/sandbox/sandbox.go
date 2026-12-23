// Package sandbox は、モデルが書いたテストを、権限もネットワークもないコンテナの中だけで動かす。
//
// テストの中身は信用しない。コンテナには、PR のソース、Go のモジュール、ビルドのキャッシュ、画面の npm のパッケージだけを見せ、環境
// 変数、トークン、ジョブのファイルは渡さない。ソースとモジュールは読み取り専用で、結果は終了コードと標準出力だけで受け取る。
// npm のパッケージのコードも信用しない。入れるときは、インストールのスクリプトを動かさず、秘密の値のないコンテナで入れる（ui.go）。
package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Outcome は、テストを動かした結果。
type Outcome string

const (
	Failed      Outcome = "再現"        // テストが落ちた
	Passed      Outcome = "通った"       // いまのコードで通る
	NotBuilt    Outcome = "コンパイルできない" // そのままではビルドできない
	NotRunnable Outcome = "動かせなかった"   // 場所や名前がおかしい、飛ばされた、環境のせいで動かない
	exitBuild           = 90
	runTimeout          = 5 * time.Minute
	maxOutput           = 1500
)

// Runner は、ソース Src のテストを動かす。Modules は go mod download 済みのモジュールの置き場所、Cache は Go のビルドの
// キャッシュ（コンテナの利用者が書ける）。GoImage と NodeImage は、Go と Node.js の入ったイメージ。
type Runner struct{ Src, Modules, Cache, GoImage, NodeImage string }

// Placed は、テストの置き場所。File はソースからのパス、Names は動かす Go のテストの名前（画面のテストでは空）。
type Placed struct {
	File  string
	Names []string
}

// UI は、画面のテスト（vitest）かを返す。Go のテストなら false。
func (p Placed) UI() bool { return strings.HasPrefix(p.File, "ui/") }

var placeLine = regexp.MustCompile(`^//.*?((?:internal|cmd|ui/src)/[\w./-]+)`)

// Place は、テスト test の置き場所を、1行目のコメントから決める。
func Place(test string) (Placed, error) {
	first, _, _ := strings.Cut(strings.TrimSpace(test), "\n")
	m := placeLine.FindStringSubmatch(first)
	if m == nil {
		return Placed{}, errors.New("1行目に、置く場所がありません")
	}
	dir := path.Clean(m[1])
	if fileName.MatchString(m[1]) {
		dir = path.Dir(dir)
	}
	in := func(root string) bool { return strings.HasPrefix(dir+"/", root+"/") }
	// いまあるテストを上書きしないよう、名前はこちらで決める。
	switch {
	case !filepath.IsLocal(dir) || !in("internal") && !in("cmd") && !in("ui/src"):
		return Placed{}, fmt.Errorf("置く場所が、ソースの internal、cmd、ui/src の中ではありません: %s", m[1])
	case in("ui/src"):
		if !uiTest.MatchString(test) {
			return Placed{}, errors.New("テストがありません")
		}
		return Placed{File: path.Join(dir, "zzReview.test.tsx")}, nil
	}
	var names []string
	for _, n := range testFunc.FindAllStringSubmatch(test, -1) {
		names = append(names, n[1])
	}
	if len(names) == 0 {
		return Placed{}, errors.New("テストの関数がありません")
	}
	return Placed{File: path.Join(dir, "zz_review_test.go"), Names: names}, nil
}

var (
	fileName = regexp.MustCompile(`\.(go|tsx?)$`)
	testFunc = regexp.MustCompile(`(?m)^func (Test\w+)\(`)
	uiTest   = regexp.MustCompile(`\b(it|test)(\.each\b.*)?\(`)
)

// Run は、テストを1つ置いて動かし、結果と、理由の分かる出力の行を返す。終わったら置いたファイルを消す。
func (r Runner) Run(ctx context.Context, test string) (Outcome, string) {
	at, err := Place(test)
	if err != nil {
		return NotRunnable, err.Error()
	}
	file := filepath.Join(r.Src, at.File)
	if info, err := os.Stat(filepath.Dir(file)); err != nil || !info.IsDir() {
		return NotRunnable, "置く場所のディレクトリがありません: " + path.Dir(at.File)
	}
	if err := os.WriteFile(file, []byte(test), 0o644); err != nil {
		return NotRunnable, err.Error()
	}
	defer os.Remove(file)

	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()
	container := fmt.Sprintf("review-test-%d", time.Now().UnixNano())
	args := r.goArgs(container, path.Dir(at.File), at.Names)
	if at.UI() {
		args = r.uiArgs(container, at.File)
	}
	cmd := exec.CommandContext(ctx, "docker", args...)
	// docker の CLI を止めてもコンテナは残るので、名前で消す。
	cmd.Cancel = func() error { return exec.Command("docker", "rm", "-f", container).Run() }
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return NotRunnable, "時間の上限（" + runTimeout.String() + "）を超えました"
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return NotRunnable, err.Error()
	}
	if at.UI() {
		return classifyUI(cmd.ProcessState.ExitCode(), string(out))
	}
	return classify(cmd.ProcessState.ExitCode(), string(out), at.Names)
}

// isolate は、テストを動かす docker run の、はじめの引数を返す。テストが見られるものと、できることを、ここで決める。
func (r Runner) isolate(container string) []string {
	return []string{"run", "--rm", "--name", container,
		"--network=none", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--user=65534:65534",
		"--pids-limit=512", "--memory=4g", "--cpus=2", "--tmpfs=/tmp:exec,size=2g",
		"--volume=" + r.Src + ":/src:ro", "--env=HOME=/tmp"}
}

func (r Runner) goArgs(container, pkg string, funcs []string) []string {
	script := fmt.Sprintf(`cd "/src/$1" && go test -c -o /tmp/review.test . || exit %d; exec /tmp/review.test -test.v -test.count=1 -test.timeout=60s -test.run "$2"`, exitBuild)
	return append(r.isolate(container), "--volume="+r.Modules+":/go/pkg/mod:ro", "--volume="+r.Cache+":/cache",
		"--env=GOCACHE=/cache", "--env=GOPROXY=off", "--env=GOTOOLCHAIN=local", "--env=CGO_ENABLED=0",
		r.GoImage, "sh", "-c", script, "sh", pkg, "^("+strings.Join(funcs, "|")+")$")
}

// classify は、終了コードと出力から結果を決める。
func classify(code int, out string, funcs []string) (Outcome, string) {
	has := func(mark string) bool {
		return slices.ContainsFunc(funcs, func(f string) bool { return strings.Contains(out, "--- "+mark+": "+f+" ") })
	}
	switch {
	case code == exitBuild:
		return NotBuilt, tail(out, "")
	case code == 0 && has("PASS"):
		return Passed, ""
	case code == 0:
		return NotRunnable, "テストが飛ばされました"
	case has("FAIL"), strings.Contains(out, "panic: "), strings.Contains(out, "fatal error: "):
		return Failed, tail(out, "_test.go:")
	default:
		return NotRunnable, tail(out, "")
	}
}

// tail は、out から、mark を含む行（なければすべての行）を、上限の長さまで返す。
func tail(out, mark string) string {
	ls := strings.Split(strings.TrimSpace(out), "\n")
	if hit := slices.DeleteFunc(slices.Clone(ls), func(l string) bool { return !strings.Contains(l, mark) }); mark != "" && len(hit) > 0 {
		ls = hit
	}
	s := strings.Join(ls, "\n")
	if r := []rune(s); len(r) > maxOutput {
		s = string(r[:maxOutput]) + "\n…"
	}
	return s
}
