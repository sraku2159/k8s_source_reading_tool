//go:build integration

// このテストは、実際の Kubernetes のリポジトリから API の型の位置を読む。通常の go test（mise run test）では動かない。
//
// 動かし方（クローンにネットワークが要る。ファイルの取り出し（checkout）は要らない）:
//
//	git clone --filter=blob:none --no-checkout --depth 1 --branch v1.36.0 https://github.com/kubernetes/kubernetes <k8s>
//	KAIDOKU_K8S_SOURCE=<k8s> KAIDOKU_K8S_V16_SOURCE=<v1.6.0 の k8s> KAIDOKU_K8S_V138_SOURCE=<v1.38.0 の k8s> go test -tags integration -count=1 -v ./internal/adapter/kinddefinitionsource/source/
//
// ディレクトリは git のリポジトリで、HEAD のコミットを読む。環境変数がなければ skip する。
package source_test

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/kinddefinitionsource/source"
	gitbrowser "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// realKind は、種類と、その型を定義したファイル。
type realKind struct {
	gvk  domain.GroupVersionKind
	file string
}

func TestRealKinds(t *testing.T) {
	checkRealKinds(t, "KAIDOKU_K8S_SOURCE", []realKind{
		{domain.GroupVersionKind{Version: "v1", Kind: "Pod"}, "staging/src/k8s.io/api/core/v1/types.go"},
		{domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}, "staging/src/k8s.io/api/apps/v1/types.go"},
		{domain.GroupVersionKind{Group: "batch", Version: "v1", Kind: "CronJob"}, "staging/src/k8s.io/api/batch/v1/types.go"},
		{domain.GroupVersionKind{Group: "rbac.authorization.k8s.io", Version: "v1", Kind: "ClusterRole"}, "staging/src/k8s.io/api/rbac/v1/types.go"},
		{domain.GroupVersionKind{Group: "internal.apiserver.k8s.io", Version: "v1alpha1", Kind: "StorageVersion"}, "staging/src/k8s.io/api/apiserverinternal/v1alpha1/types.go"},
		{domain.GroupVersionKind{Group: "apiextensions.k8s.io", Version: "v1", Kind: "CustomResourceDefinition"}, "staging/src/k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1/types.go"},
		{domain.GroupVersionKind{Group: "apiregistration.k8s.io", Version: "v1", Kind: "APIService"}, "staging/src/k8s.io/kube-aggregator/pkg/apis/apiregistration/v1/types.go"},
	})
}

// CustomResourceDefinition の型が apiextensions-api に移った Kubernetes（v1.38 から）の作業ツリーで確かめる。
func TestRealKindsAfterAPIExtensionsModule(t *testing.T) {
	checkRealKinds(t, "KAIDOKU_K8S_V138_SOURCE", []realKind{
		{domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}, "staging/src/k8s.io/api/apps/v1/types.go"},
		{domain.GroupVersionKind{Group: "apiextensions.k8s.io", Version: "v1", Kind: "CustomResourceDefinition"}, "staging/src/k8s.io/apiextensions-api/pkg/apis/apiextensions/v1/types.go"},
		{domain.GroupVersionKind{Group: "apiregistration.k8s.io", Version: "v1", Kind: "APIService"}, "staging/src/k8s.io/kube-aggregator/pkg/apis/apiregistration/v1/types.go"},
	})
}

// k8s.io/api のない古い Kubernetes（v1.6・v1.7）の作業ツリーで確かめる。
func TestRealKindsBeforeAPIModule(t *testing.T) {
	checkRealKinds(t, "KAIDOKU_K8S_V16_SOURCE", []realKind{
		{domain.GroupVersionKind{Version: "v1", Kind: "Pod"}, "pkg/api/v1/types.go"},
		{domain.GroupVersionKind{Group: "extensions", Version: "v1beta1", Kind: "Deployment"}, "pkg/apis/extensions/v1beta1/types.go"},
		{domain.GroupVersionKind{Group: "apps", Version: "v1beta1", Kind: "Deployment"}, "pkg/apis/apps/v1beta1/types.go"},
		{domain.GroupVersionKind{Group: "rbac.authorization.k8s.io", Version: "v1beta1", Kind: "ClusterRole"}, "pkg/apis/rbac/v1beta1/types.go"},
	})
}

// checkRealKinds は、環境変数 env の指す作業ツリーで、kinds の型が期待するファイルに見つかるかを確かめる。
func checkRealKinds(t *testing.T, env string, kinds []realKind) {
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
	s, err := source.New(b)
	if err != nil {
		t.Fatal(err)
	}
	src := domain.ResolvedSource{Commit: strings.TrimSpace(string(out)), WorkTree: dir}
	for _, c := range kinds {
		got, err := s.Definition(t.Context(), src, c.gvk)
		if err != nil {
			t.Errorf("Definition(%+v): %v", c.gvk, err)
			continue
		}
		if got.File != c.file || got.Line < 1 {
			t.Errorf("Definition(%+v) = %+v, want in %s", c.gvk, got, c.file)
		}
	}
}
