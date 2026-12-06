//go:build k8sbuild

// 実際に make を動かして、計画のバイナリの場所が make の出力と一致することを確かめる受入テスト。
// ネットワーク（Go の取得）と数分のビルドが要るので、通常の `go test` には含めない。動かし方:
//
//	git clone --depth 1 --branch v1.36.0 https://github.com/kubernetes/kubernetes <dir136>
//	git clone --depth 1 --branch v1.37.0 https://github.com/kubernetes/kubernetes <dir137>
//	K8S_SRC_V1_36_0=<dir136> K8S_SRC_V1_37_0=<dir137> go test -tags k8sbuild -run TestBinaryLocation -v -timeout 60m \
//	    ./internal/adapter/builder/kubernetes/
//
// 環境変数のないバージョンは skip する。K8S_BUILD_TARGET でビルドの対象を変えられる（既定は cmd/kube-apiserver）。
// mise がない環境では、計画のコマンドの `mise exec go@<版> --` を外し、GOTOOLCHAIN=go<版> を env に足して実行する。
package kubernetes_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestBinaryLocation(t *testing.T) {
	target := os.Getenv("K8S_BUILD_TARGET")
	if target == "" {
		target = "cmd/kube-apiserver"
	}
	for _, tag := range []string{"v1.36.0", "v1.37.0"} {
		t.Run(tag, func(t *testing.T) {
			envName := "K8S_SRC_" + strings.NewReplacer("v", "V", ".", "_").Replace(tag)
			dir := os.Getenv(envName)
			if dir == "" {
				t.Skipf("%s is not set", envName)
			}
			goVer, err := os.ReadFile(filepath.Join(dir, ".go-version"))
			if err != nil {
				t.Fatal(err)
			}
			plan, err := kubernetes.Builder{}.Plan(domain.BuildSource{Dir: dir, GoVersion: strings.TrimSpace(string(goVer))}, target)
			if err != nil {
				t.Fatal(err)
			}
			args := plan.Command.Args
			env := append(os.Environ(), plan.Command.Env...)
			if _, err := exec.LookPath("mise"); err != nil {
				i := 0
				for i < len(args) && args[i] != "--" {
					i++
				}
				args = args[i+1:]
				env = append(env, "GOTOOLCHAIN=go"+plan.Source.GoVersion)
			}
			cmd := exec.Command(args[0], args[1:]...)
			cmd.Dir, cmd.Env = plan.Command.Dir, env
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%q: %v\n%s", plan.Command.Args, err, out)
			}
			fi, err := os.Stat(plan.Binary)
			if err != nil {
				t.Fatalf("make did not produce the planned binary %s: %v", plan.Binary, err)
			}
			if !fi.Mode().IsRegular() || fi.Mode()&0o111 == 0 {
				t.Errorf("%s is not an executable file: %v", plan.Binary, fi.Mode())
			}
			t.Logf("planned binary exists: %s (%d bytes)", plan.Binary, fi.Size())
		})
	}
}
