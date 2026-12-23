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
	const body = "\npackage a\n\nfunc TestA(t *testing.T) {}\nfunc helper() {}\nfunc TestB(t *testing.T) {}\n"
	for first, want := range map[string]string{
		"// internal/adapter/a/a_test.go":           "internal/adapter/a/zz_review_test.go",
		"// 置く場所: src/internal/adapter/a/b_test.go": "internal/adapter/a/zz_review_test.go",
		"// internal/adapter/a":                     "internal/adapter/a/zz_review_test.go",
		"// internal/../../etc/a_test.go":           "",
		"// internal/a/../../../b_test.go":          "",
		"// experiments/a_test.go":                  "",
		"package a":                                 "",
	} {
		got, names, err := Place(first + body)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("Place(%q) = %q, %v、期待は %q", first, got, err, want)
		}
		if err == nil && !slices.Equal(names, []string{"TestA", "TestB"}) {
			t.Errorf("名前 = %v", names)
		}
	}
	if _, _, err := Place("// internal/a/a_test.go\npackage a\n"); err == nil {
		t.Error("テストの関数がないのに、置けました")
	}
}

// コンテナに渡すものを固定する。変えるときは、テストから secrets とネットワークが見えないことを確かめ直す。
func TestArgsIsolate(t *testing.T) {
	args := Runner{Src: "/w/src", Modules: "/w/mod", Cache: "/w/cache", Image: "golang:1.2.3"}.args("c", "internal/a", []string{"TestA"})
	for _, want := range []string{"--network=none", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--user=65534:65534",
		"--volume=/w/src:/src:ro", "--volume=/w/mod:/go/pkg/mod:ro"} {
		if !slices.Contains(args, want) {
			t.Errorf("%s がありません", want)
		}
	}
	envs := map[string]bool{"HOME": true, "GOCACHE": true, "GOPROXY": true, "GOTOOLCHAIN": true, "CGO_ENABLED": true}
	for _, a := range args {
		if v, ok := strings.CutPrefix(a, "--env="); ok {
			name, _, set := strings.Cut(v, "=")
			if !envs[name] || !set {
				t.Errorf("ジョブの環境変数を渡しています: %s", a)
			}
		}
		if strings.HasPrefix(a, "--env-file") || strings.HasPrefix(a, "--privileged") || strings.Contains(a, "docker.sock") {
			t.Errorf("渡してはいけない引数です: %s", a)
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
	r := Runner{Src: filepath.Join(work, "src"), Modules: filepath.Join(work, "mod"), Cache: filepath.Join(work, "cache"), Image: image}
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
