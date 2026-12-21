package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	kubebuilder "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/kubernetes"
	componentbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	sourcebuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcecatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 拡張性の受入条件の「試験用のコンポーネントを定義だけで追加する」: 定義を1つ足すだけで、登録してある実装
// （ソースの定義、ビルドの方法、子プロセスの ComponentRuntime）がそのコンポーネントを受け入れる。
func TestTestComponentIsAddedByDefinitionOnly(t *testing.T) {
	ctx := context.Background()
	test := domain.ComponentDefinition{
		Name:        "kaidoku-test-watcher",
		Source:      sourcebuiltin.SourceKubernetes,
		Builder:     kubebuilder.Name,
		BuildTarget: "cmd/kaidoku-test-watcher",
		Args:        []string{"--kubeconfig={{certs}}/kaidoku-test-watcher.kubeconfig"},
		DependsOn:   []domain.ComponentName{componentbuiltin.KubeAPIServer},
		Certificates: []domain.CertificateRequest{
			{Name: "kaidoku-test-watcher", CommonName: "kaidoku-test-watcher", Usage: domain.CertificateClient},
		},
		Connections: []domain.Connection{{To: componentbuiltin.KubeAPIServer, Label: "watch"}},
	}
	catalog, err := componentbuiltin.New(append(componentbuiltin.ControlPlane(), test)...)
	if err != nil {
		t.Fatal(err)
	}
	env := Env{WorkDir: t.TempDir(), Catalog: catalog}
	sources, err := sourceCatalogs.Select(env, map[string]string{"sourcecatalog": sourcebuiltin.Name})
	if err != nil {
		t.Fatal(err)
	}
	builderSet, err := builders.All(env)
	if err != nil {
		t.Fatal(err)
	}
	readerSet, err := dependencyReaders.All(env)
	if err != nil {
		t.Fatal(err)
	}
	if err := validateDefinitions(ctx, catalog, sources, builderSet, readerSet); err != nil {
		t.Fatalf("definitions with the test component: %v", err)
	}

	// 定義の Builder の名前で、登録してあるビルドの方法が計画を作る。ビルドの方法は、参照先の hack/lib/golang.sh を読んで変数を選ぶ。
	script := filepath.Join(env.WorkDir, "kubernetes", "hack", "lib", "golang.sh")
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte(`if [[ "${DBG:-}" == 1 ]]; then`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := domain.BuildSource{Dir: filepath.Join(env.WorkDir, "kubernetes"), GoVersion: "1.26.0"}
	if _, err := builderSet[test.Builder].Plan(src, test.BuildTarget); err != nil {
		t.Errorf("plan the test component: %v", err)
	}

	// 起動の順番は依存に従い、kube-apiserver の後になる。
	defs, err := catalog.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	order, err := domain.StartOrder(defs)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Index(order, test.Name) < slices.Index(order, componentbuiltin.KubeAPIServer) {
		t.Errorf("start order = %v, want %s after %s", order, test.Name, componentbuiltin.KubeAPIServer)
	}

	// 子プロセスの ComponentRuntime は、Env の Catalog から試験用のコンポーネントを管理する。
	runtime, err := componentRuntimes.Select(env, map[string]string{"componentruntime": process.Name})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := runtime.(*process.Runtime).Close(); err != nil {
			t.Error(err)
		}
	})
	status, err := runtime.LastBuild(ctx, test.Name)
	if err != nil {
		t.Fatalf("LastBuild of the test component: %v", err)
	}
	if status.Phase != domain.BuildNone {
		t.Errorf("build phase = %q, want %q", status.Phase, domain.BuildNone)
	}
}
