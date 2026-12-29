package main

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	commonv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/common/v1"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// 起動の前の確認は、取得の実装（sourcefetcher=git）が前に取り込んだクローンから、etcd と Go のバージョンを読む。クローンになければ
// 読めない。
func TestLocalDependencyReadsTheFetcherClone(t *testing.T) {
	repo := newKubernetesRepo(t)
	env := Env{WorkDir: t.TempDir(), Use: map[string]string{"sourcefetcher": "git"}}
	read, err := newLocalReader(env)
	if err != nil {
		t.Fatal(err)
	}
	local, err := newLocalDependency(env, read)
	if err != nil {
		t.Fatal(err)
	}
	localGo, err := newLocalGo(env, read)
	if err != nil {
		t.Fatal(err)
	}
	rule := etcdRule(t)
	from := domain.SourceSpec{Location: repo, Ref: "v1.20.15"}
	if got, err := local(t.Context(), rule, from); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("before the clone = %+v, %v, want ErrNotFound", got, err)
	}
	if got, err := localGo(t.Context(), from); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Go before the clone = %+v, %v, want ErrNotFound", got, err)
	}
	fetcher, err := sourceFetchers.Select(env, env.Use)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fetcher.Resolve(t.Context(), from); err != nil {
		t.Fatal(err)
	}
	if got, err := local(t.Context(), rule, from); err != nil || got.Version != "3.4.13" {
		t.Errorf("after the clone = %+v, %v, want 3.4.13", got, err)
	}
	if got, err := localGo(t.Context(), from); err != nil || got.Version != "1.8.7" || got.Declared != "1.7.5" {
		t.Errorf("Go after the clone = %+v, %v, want 1.8.7 instead of 1.7.5", got, err)
	}
	rule.Reader = "unknown"
	if _, err := local(t.Context(), rule, from); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("with an unknown reader = %v, want ErrNotReady", err)
	}
}

// newKubernetesRepo は、etcd 3.4.13 と Go 1.7.5 を使うと書いた v1.20.15 のタグを持つリポジトリを作る。
func newKubernetesRepo(t *testing.T) string {
	t.Helper()
	repo, git := newGitRepo(t)
	for name, content := range map[string]string{
		"build/dependencies.yaml":         "dependencies:\n  - name: \"etcd\"\n    version: 3.4.13\n",
		"build/build-image/cross/VERSION": "v1.7.5-2\n",
	} {
		path := filepath.Join(repo, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("add", "-A")
	git("commit", "--quiet", "-m", "tagged")
	git("tag", "v1.20.15")
	return repo
}

// 起動の前の確認の API は、クローンが手元にあれば、まだ一度も起動していなくても、従う etcd のバージョンを返す。
func TestPreviewStartReadsTheClone(t *testing.T) {
	repo := newKubernetesRepo(t)
	use := useFakes()
	use["sourcefetcher"] = "git"
	delete(use, "sourcecatalog")
	workDir := t.TempDir()
	base := startAppWith(t, options{workDir: workDir, use: use})
	fetcher, err := sourceFetchers.Select(Env{WorkDir: workDir}, use)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fetcher.Resolve(t.Context(), domain.SourceSpec{Location: repo, Ref: "v1.20.15"}); err != nil {
		t.Fatal(err)
	}
	client := uiv1connect.NewClusterServiceClient(http.DefaultClient, base+"/api")
	resp, err := client.PreviewStart(t.Context(), connect.NewRequest(&uiv1.PreviewStartRequest{Plan: &uiv1.StartPlan{
		Pins: map[string]*commonv1.SourceSpec{"kubernetes": {Location: repo, Ref: "v1.20.15"}},
	}}))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range resp.Msg.GetComponents() {
		if c.GetComponent() == "etcd" {
			if got := c.GetPlanned().GetRef(); got != "v3.4.13" {
				t.Errorf("planned etcd = %q, want v3.4.13", got)
			}
			return
		}
	}
	t.Errorf("components = %v, want etcd", resp.Msg.GetComponents())
}

// etcdRule は、ソースのデフォルトの定義の、etcd のバージョンを Kubernetes に従って決める規則を返す。
func etcdRule(t *testing.T) domain.DependencyRule {
	t.Helper()
	catalog, err := sourceCatalogs.Select(Env{WorkDir: t.TempDir()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defs, err := catalog.Sources(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range defs {
		if d.Name == "etcd" && d.Follow != nil {
			return *d.Follow
		}
	}
	t.Fatal("the etcd source follows nothing")
	return domain.DependencyRule{}
}
