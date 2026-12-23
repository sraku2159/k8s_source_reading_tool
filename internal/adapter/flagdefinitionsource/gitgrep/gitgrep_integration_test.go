//go:build integration

// このテストは、実際の Kubernetes のリポジトリから起動オプションの定義を探す。通常の go test（mise run test）では
// 動かない。
//
// 動かし方（クローンにネットワークが要る。ファイルの取り出し（checkout）は要らない）:
//
//	git clone --no-checkout --depth 1 --branch v1.36.0 https://github.com/kubernetes/kubernetes <k8s>
//	KAIDOKU_K8S_SOURCE=<k8s> KAIDOKU_K8S_V16_SOURCE=<v1.6.0 の k8s> go test -tags integration -count=1 -v ./internal/adapter/flagdefinitionsource/gitgrep/
//
// ディレクトリは git のリポジトリで、HEAD のコミットを読む。環境変数がなければ skip する。
package gitgrep_test

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/flagdefinitionsource/gitgrep"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// realFlag は、起動オプションと、最初の候補のファイル。
type realFlag struct {
	component domain.ComponentName
	name      string
	file      string
}

func TestRealFlags(t *testing.T) {
	checkRealFlags(t, "KAIDOKU_K8S_SOURCE", []realFlag{
		{"kubelet", "max-pods", "cmd/kubelet/app/options/options.go"},
		{"kubelet", "feature-gates", "cmd/kubelet/app/options/options.go"},
		{"kube-apiserver", "secure-port", "staging/src/k8s.io/apiserver/pkg/server/options/serving.go"},
		{"kube-apiserver", "etcd-servers", "staging/src/k8s.io/apiserver/pkg/server/options/etcd.go"},
		{"kube-apiserver", "feature-gates", "staging/src/k8s.io/component-base/compatibility/registry.go"},
		{"kube-controller-manager", "concurrent-deployment-syncs", "cmd/kube-controller-manager/app/options/deploymentcontroller.go"},
		{"kube-scheduler", "leader-elect", "staging/src/k8s.io/component-base/config/options/leaderelectionconfig.go"},
	})
}

// kube-scheduler が plugin/cmd にある古い Kubernetes（v1.6〜v1.9）の作業ツリーで確かめる。
func TestRealFlagsOfPluginCommands(t *testing.T) {
	checkRealFlags(t, "KAIDOKU_K8S_V16_SOURCE", []realFlag{
		{"kube-scheduler", "port", "plugin/cmd/kube-scheduler/app/options/options.go"},
		{"kube-controller-manager", "port", "cmd/kube-controller-manager/app/options/options.go"},
		{"kube-apiserver", "etcd-servers", "staging/src/k8s.io/apiserver/pkg/server/options/etcd.go"},
	})
}

// checkRealFlags は、環境変数 env の指す作業ツリーで、flags の最初の候補が期待するファイルかを確かめる。
func checkRealFlags(t *testing.T, env string, flags []realFlag) {
	t.Helper()
	dir := os.Getenv(env)
	if dir == "" {
		t.Skip(env + " is not set")
	}
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatalf("git rev-parse HEAD in %s: %v", dir, err)
	}
	src := domain.ResolvedSource{Commit: strings.TrimSpace(string(out)), WorkTree: dir}
	s := gitgrep.New(t.TempDir())
	for _, c := range flags {
		got, err := s.Definitions(t.Context(), c.component, src, c.name)
		if err != nil {
			t.Errorf("Definitions(%s, %q): %v", c.component, c.name, err)
			continue
		}
		if len(got) == 0 || got[0].File != c.file {
			t.Errorf("Definitions(%s, %q) = %+v, want %s first", c.component, c.name, got, c.file)
		}
	}
}
