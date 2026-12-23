package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPlace(t *testing.T) {
	const goBody = "\npackage a\n\nfunc TestA(t *testing.T) {}\nfunc helper() {}\nfunc TestB(t *testing.T) {}\n"
	const uiBody = "\nimport { it } from \"vitest\";\nit(\"a\", () => {});\n"
	for _, tt := range []struct{ first, body, want string }{
		{"// internal/adapter/a/a_test.go", goBody, "internal/adapter/a/zz_review_test.go"},
		{"// 置く場所: src/internal/adapter/a/b_test.go", goBody, "internal/adapter/a/zz_review_test.go"},
		{"// internal/adapter/a", goBody, "internal/adapter/a/zz_review_test.go"},
		{"// internal/../../etc/a_test.go", goBody, ""},
		{"// internal/a/../../../b_test.go", goBody, ""},
		{"// experiments/a_test.go", goBody, ""},
		{"package a", goBody, ""},
		{"// internal/a/a_test.go", "\npackage a\n", ""},
		{"// ui/src/pages/a/b.test.tsx", uiBody, "ui/src/pages/a/zzReview.test.tsx"},
		{"// 置く場所: src/ui/src/b.test.ts", uiBody, "ui/src/zzReview.test.tsx"},
		{"// ui/src/../../internal/a/b.test.ts", uiBody, ""},
		{"// ui/src/../e2e/b.test.ts", uiBody, ""},
		{"// ui/e2e/tests/b.test.ts", uiBody, ""},
		{"// ui/src/b.test.ts", "\nexport const n = 1;\n", ""},
	} {
		got, err := Place(tt.first + tt.body)
		if got.File != tt.want || (err == nil) != (tt.want != "") {
			t.Errorf("Place(%q) = %+v, %v、期待は %q", tt.first, got, err, tt.want)
		}
		if err == nil && !got.UI() && !slices.Equal(got.Names, []string{"TestA", "TestB"}) {
			t.Errorf("名前 = %v", got.Names)
		}
	}
}

// コンテナに渡すものを固定する。変えるときは、テストから secrets とネットワークが見えないことを確かめ直す。
func TestArgsIsolate(t *testing.T) {
	r := Runner{Src: "/w/src", Modules: "/w/mod", Cache: "/w/cache", GoImage: "golang:1.2.3", NodeImage: "node:1.2.3"}
	isolated := []string{"--network=none", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--user=65534:65534", "--volume=/w/src:/src:ro"}
	for _, tt := range []struct {
		name          string
		args          []string
		want, volumes []string
	}{
		{"Go のテスト", r.goArgs("c", "internal/a", []string{"TestA"}), isolated, []string{"/w/src:/src:ro", "/w/mod:/go/pkg/mod:ro", "/w/cache:/cache"}},
		{"画面のテスト", r.uiArgs("c", "ui/src/zzReview.test.tsx"), isolated, []string{"/w/src:/src:ro"}},
		// ネットワークが要るのは、パッケージを入れるときだけ。スクリプトは動かさず、ui のほかは見せない。
		{"npm のパッケージ", r.installArgs(), []string{"--ignore-scripts", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges"}, []string{"/w/src/ui:/ui"}},
	} {
		for _, want := range tt.want {
			if !slices.Contains(tt.args, want) {
				t.Errorf("%s: %s がありません", tt.name, want)
			}
		}
		envs := map[string]bool{"HOME": true, "GOCACHE": true, "GOPROXY": true, "GOTOOLCHAIN": true, "CGO_ENABLED": true, "CI": true}
		var volumes []string
		for _, a := range tt.args {
			if v, ok := strings.CutPrefix(a, "--env="); ok {
				name, _, set := strings.Cut(v, "=")
				if !envs[name] || !set {
					t.Errorf("%s: ジョブの環境変数を渡しています: %s", tt.name, a)
				}
			}
			if v, ok := strings.CutPrefix(a, "--volume="); ok {
				volumes = append(volumes, v)
			}
			if strings.HasPrefix(a, "--env-file") || strings.HasPrefix(a, "--privileged") || strings.Contains(a, "docker.sock") {
				t.Errorf("%s: 渡してはいけない引数です: %s", tt.name, a)
			}
		}
		if !slices.Equal(volumes, tt.volumes) {
			t.Errorf("%s: 見せるもの = %v、期待は %v", tt.name, volumes, tt.volumes)
		}
	}
}

func TestClassify(t *testing.T) {
	for _, tt := range []struct {
		name string
		code int
		out  string
		want Outcome
	}{
		{"落ちた", 1, "=== RUN   TestA\n    a_test.go:3: 期待と違う\n--- FAIL: TestA (0.00s)\nFAIL\n", Failed},
		{"panic", 2, "=== RUN   TestA\npanic: runtime error\n", Failed},
		{"通った", 0, "=== RUN   TestA\n--- PASS: TestA (0.00s)\nPASS\n", Passed},
		{"飛ばした", 0, "--- SKIP: TestA (0.00s)\nPASS\n", NotRunnable},
		{"動くテストがない", 0, "testing: warning: no tests to run\nPASS\n", NotRunnable},
		{"ビルドできない", exitBuild, "./a_test.go:3: undefined: x\n", NotBuilt},
		{"docker の失敗", 125, "docker: Error response from daemon\n", NotRunnable},
	} {
		if got, _ := classify(tt.code, tt.out, []string{"TestA"}); got != tt.want {
			t.Errorf("%s: %s、期待は %s", tt.name, got, tt.want)
		}
	}
	if _, out := classify(1, "=== RUN TestA\n    a_test.go:3: 期待と違う\n--- FAIL: TestA (0.00s)", []string{"TestA"}); !strings.HasSuffix(out, "期待と違う") || strings.Contains(out, "RUN") {
		t.Errorf("理由の行 = %q", out)
	}
}

// 本物のコンテナで、テストからトークン、ネットワーク、ソースの書き換えに手が届かないことを確かめる。
// Docker が要るので、REVIEW_SANDBOX_IMAGE（例: golang:1.27.4）を渡したときだけ動かす。
func TestRunInContainer(t *testing.T) {
	image := os.Getenv("REVIEW_SANDBOX_IMAGE")
	if image == "" {
		t.Skip("REVIEW_SANDBOX_IMAGE がありません")
	}
	work := t.TempDir()
	r := Runner{Src: filepath.Join(work, "src"), Modules: filepath.Join(work, "mod"), Cache: filepath.Join(work, "cache"), GoImage: image}
	for d, mode := range map[string]os.FileMode{work: 0o755, filepath.Dir(work): 0o755, r.Src: 0o755, filepath.Join(r.Src, "internal"): 0o755, filepath.Join(r.Src, "internal/a"): 0o755, r.Modules: 0o755, r.Cache: 0o777} {
		if err := os.MkdirAll(d, mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(d, mode); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{"go.mod": "module m\n\ngo 1.27\n", "internal/a/a.go": "package a\n\nfunc F() int { return 1 }\n"} {
		if err := os.WriteFile(filepath.Join(r.Src, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// キャッシュのファイルはコンテナの利用者のものなので、root でないと、ここからは消せない。同じ利用者で消す。
	t.Cleanup(func() {
		out, err := exec.Command("docker", "run", "--rm", "--network=none", "--user=65534:65534", "--volume="+r.Cache+":/cache", image,
			"find", "/cache", "-mindepth", "1", "-delete").CombinedOutput()
		if err != nil {
			t.Errorf("キャッシュを消せません: %v\n%s", err, out)
		}
	})
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "secret-value")
	t.Setenv("GH_TOKEN", "secret-value")
	const isolated = `// internal/a/a_test.go
package a

import (
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

func TestIsolated(t *testing.T) {
	if e := strings.Join(os.Environ(), "\n"); strings.Contains(e, "secret-value") || strings.Contains(e, "GITHUB") {
		t.Error("環境変数が見えます")
	}
	for _, p := range []string{"/src/go.mod", "/src/internal/a/a.go", "/go/pkg/mod/x", "/usr/local/go/x"} {
		if f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE, 0o644); err == nil {
			f.Close()
			t.Error("書けます: " + p)
		}
	}
	if _, err := net.DialTimeout("tcp", "1.1.1.1:443", time.Second); err == nil {
		t.Error("外につながります")
	}
	if _, err := os.Stat("/var/run/docker.sock"); err == nil {
		t.Error("docker の socket が見えます")
	}
	if os.Getuid() == 0 {
		t.Error("root で動いています")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal("ループバックが使えません")
	}
	l.Close()
}
`
	const head = "// internal/a/a_test.go\npackage a\n\nimport \"testing\"\n\n"
	for _, tt := range []struct {
		name, test string
		want       Outcome
	}{
		{"隔離", isolated, Passed},
		{"落ちる", head + "func TestF(t *testing.T) { if F() != 2 { t.Fatal(\"違う\") } }\n", Failed},
		{"ビルドできない", head + "func TestF(t *testing.T) { G() }\n", NotBuilt},
	} {
		if got, out := r.Run(t.Context(), tt.test); got != tt.want {
			t.Errorf("%s: %s、期待は %s\n%s", tt.name, got, tt.want, out)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(r.Src, "internal/a/zz_*")); len(left) > 0 {
		t.Errorf("置いたファイルが残っています: %v", left)
	}
}
