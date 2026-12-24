//go:build integration

// このテストは、実際の Kubernetes と etcd のリポジトリから feature gate の定義を読む。通常の go test
// （mise run test）では動かない。
//
// 動かし方（クローンにネットワークが要る。ファイルの取り出し（checkout）は要らない）:
//
//	git clone --filter=blob:none --no-checkout --depth 1 --branch v1.36.0 https://github.com/kubernetes/kubernetes <k8s>
//	git clone --filter=blob:none --no-checkout --depth 1 --branch v3.6.0 https://github.com/etcd-io/etcd <etcd>
//	KAIDOKU_K8S_SOURCE=<k8s> KAIDOKU_ETCD_SOURCE=<etcd> \
//	  go test -tags integration -count=1 -v ./internal/adapter/featuregatesource/source/
//
// 各ディレクトリは git のリポジトリで、HEAD のコミットを読む。環境変数のないほうは skip する。
// KAIDOKU_K8S_HELP に --help の出力のファイルを渡すと、--feature-gates に並ぶ（GA でない）feature gate の名前、段階、
// デフォルト値が、ソースから読んだものと一致するかも確かめる。kube-controller-manager だけが並べるものがあるので
// （v1.38.0 の LeaderElectionRecovery など）、kube-controller-manager の出力を渡す。
package source_test

import (
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/featuregatesource/source"
	gitbrowser "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceversion"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func realFixture(t *testing.T, env string, component domain.ComponentName) contract.FeatureGateSourceFixture {
	t.Helper()
	dir := os.Getenv(env)
	if dir == "" {
		t.Skip(env + " is not set")
	}
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatalf("git rev-parse HEAD in %s: %v", dir, err)
	}
	b, err := gitbrowser.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := source.New(b, sourceversion.KubeVersionRules)
	if err != nil {
		t.Fatal(err)
	}
	return contract.FeatureGateSourceFixture{
		Source:    s,
		Component: component,
		Resolved:  domain.ResolvedSource{Commit: strings.TrimSpace(string(out)), WorkTree: dir},
	}
}

func TestContractKubernetes(t *testing.T) {
	contract.RunFeatureGateSource(t, func(t *testing.T) contract.FeatureGateSourceFixture {
		return realFixture(t, "KAIDOKU_K8S_SOURCE", "kube-apiserver")
	})
}

func TestContractEtcd(t *testing.T) {
	contract.RunFeatureGateSource(t, func(t *testing.T) contract.FeatureGateSourceFixture {
		return realFixture(t, "KAIDOKU_ETCD_SOURCE", "etcd")
	})
}

var helpGate = regexp.MustCompile(`^\s+kube:([A-Za-z0-9]+)=true\|false \(([A-Z]+) - default=(true|false)\)`)

func TestMatchesHelp(t *testing.T) {
	helpFile := os.Getenv("KAIDOKU_K8S_HELP")
	if helpFile == "" {
		t.Skip("KAIDOKU_K8S_HELP is not set")
	}
	f := realFixture(t, "KAIDOKU_K8S_SOURCE", "kube-apiserver")
	help, err := os.ReadFile(helpFile)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{}
	for _, line := range strings.Split(string(help), "\n") {
		if m := helpGate.FindStringSubmatch(line); m != nil && m[1] != "AllAlpha" && m[1] != "AllBeta" {
			want[m[1]] = strings.ToLower(m[2]) + " " + m[3]
		}
	}
	gates, err := f.Source.List(t.Context(), f.Component, f.Resolved)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	keps := 0
	for _, g := range gates {
		if g.KEP != nil {
			keps++
		}
		// --help は、GA、deprecated と、デフォルト値に固定された feature gate を並べない。
		if g.Stage == domain.StageGA || g.Stage == domain.StageDeprecated || g.LockToDefault {
			continue
		}
		got[g.Name] = string(g.Stage) + " " + map[bool]string{true: "true", false: "false"}[g.Default]
	}
	for name, w := range want {
		if got[name] != w {
			t.Errorf("%s: source says %q, --help says %q", name, got[name], w)
		}
	}
	for name, g := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("%s (%s) is in the source but not in --help", name, g)
		}
	}
	t.Logf("%d gates in total (%d with a KEP), %d shown in --help", len(gates), keps, len(want))
}
