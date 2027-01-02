package main

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"connectrpc.com/connect"

	diskinventory "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/diskinventory/local"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// ソース、ビルドのキャッシュ、バイナリ、ツールが、それぞれのディレクトリから一覧に出て、使っていないバージョンは消せる。コンポーネントの
// データは数えない。
func TestAppServesDiskUsage(t *testing.T) {
	work, shared := t.TempDir(), t.TempDir()
	put := func(root, path string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, 1<<16), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const commit = "0123456789abcdef0123456789abcdef01234567"
	put(work, "source/kubernetes/"+commit+"/go.mod")
	put(work, "source/kubernetes/"+commit+"/_output/bin/kube-apiserver")
	put(work, "components/etcd/data/member")
	put(work, "gopls-cache/x")
	put(shared, "build/components/kube-apiserver/builds/build-1/kube-apiserver")
	put(shared, "mise/installs/go/1.24.6/bin/go")
	put(shared, "mise/cache/x")
	put(shared, "gomodcache/example.com/m@v1.0.0/m.go")
	put(shared, "tools/delve/v1.27.2/dlv")

	base := startAppWith(t, options{workDir: work, tools: sharedTools(shared, buildBox, []domain.ComponentName{"kube-apiserver"})})
	client := uiv1connect.NewDiskServiceClient(http.DefaultClient, base+"/api")
	res, err := client.GetDiskUsage(t.Context(), connect.NewRequest(&uiv1.GetDiskUsageRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if vs := res.Msg.GetVersions(); len(vs) != 1 || vs[0].GetCommit() != commit || vs[0].GetSourceBytes() == 0 || vs[0].GetCacheBytes() == 0 {
		t.Errorf("versions = %v, want %s with its source and its build cache", vs, commit)
	}
	sizes := map[string]int64{}
	for _, e := range res.Msg.GetOthers() {
		sizes[e.GetKind()+"/"+e.GetName()] = e.GetBytes()
	}
	for _, name := range []string{"binary/kube-apiserver", "go/1.24.6", "delve/v1.27.2", "modules/", "tool-cache/cache", "navigator/gopls-cache"} {
		if sizes[name] == 0 {
			t.Errorf("no size of %s in %v", name, sizes)
		}
	}
	if _, ok := sizes["binary/etcd"]; ok {
		t.Errorf("the data of etcd is counted as its binaries: %v", sizes)
	}

	// ビルドのキャッシュだけを消すと、ソースは残る。ソースを消すと、一覧からなくなる。
	for _, kind := range []domain.DiskKind{domain.DiskBuildCache, domain.DiskSource} {
		req := &uiv1.RemoveDiskVersionsRequest{Removals: []*uiv1.DiskRemoval{{Kind: string(kind), Source: "kubernetes", Commit: commit}}}
		if _, err := client.RemoveDiskVersions(t.Context(), connect.NewRequest(req)); err != nil {
			t.Fatal(err)
		}
		res, err := client.GetDiskUsage(t.Context(), connect.NewRequest(&uiv1.GetDiskUsageRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		vs := res.Msg.GetVersions()
		if kind == domain.DiskBuildCache && (len(vs) != 1 || vs[0].GetCacheBytes() != 0 || vs[0].GetSourceBytes() == 0) || kind == domain.DiskSource && len(vs) != 0 {
			t.Errorf("versions after removing the %s = %v", kind, vs)
		}
	}

	build, err := client.GetBuildSpace(t.Context(), connect.NewRequest(&uiv1.GetBuildSpaceRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if got := build.Msg; got.GetSpace().GetTotalBytes() == 0 || len(got.GetEstimates()) != len(diskReferences) {
		t.Errorf("GetBuildSpace = %v, want the space and an estimate of each source", got)
	}
}

// ツールは、共有ボリュームの中だけを数え（使う人の mise などは数えない）、Delve はビルドのコンテナが入れる場所を数える。
func TestSharedToolsAreInTheSharedDirectory(t *testing.T) {
	tools := sharedTools(sharedDir, buildBox, []domain.ComponentName{"etcd"})
	for _, d := range tools {
		if !within(d.Path, sharedDir) {
			t.Errorf("%s is outside of %s", d.Path, sharedDir)
		}
	}
	if !slices.ContainsFunc(tools, func(d diskinventory.Dir) bool { return d.Kind == domain.DiskDelve && d.Path == delveDir }) {
		t.Errorf("%s is not in %v", delveDir, tools)
	}
}
