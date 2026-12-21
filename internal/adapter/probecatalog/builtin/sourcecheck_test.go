//go:build sourcecheck

package builtin

// 組み込みの定義が、本物の参照先のソースにすべて置けること（UnplacedFor が空で、関数が実在し、anchor が関数の本体の
// 中のちょうど1つの行を指し、式が読む変数がその位置で見えること。確かめ方は Catalog と同じ）を確かめる。同じ関数の
// 入口も観測する行の定義は、行が関数の最初の文でないことも確かめる（名前のある戻り値のない関数では、入口と最初の文が
// 同じ番地になりえて、Delve は同じ番地に2つを置けない。#88、PR #108）。
//
// 参照先のソースが要るので build tag で分ける。バージョンごとに、タグを取り出した git のリポジトリを渡して動かす。
// 定義はそのリポジトリの HEAD のコミットで ProbesFor から得る。
//
//	KAIDOKU_K8S_SRC=/path/to/kubernetes@v1.36.0 KAIDOKU_ETCD_SRC=/path/to/etcd@v3.6.8 \
//	  go test -count=1 -tags sourcecheck ./internal/adapter/probecatalog/builtin/
//
// etcd のバージョンは、Kubernetes の build/dependencies.yaml の etcd のバージョン（v1.35.0 は 3.6.6、v1.36.0 は 3.6.8、
// v1.37.0 は 3.7.0）。Kubernetes の側で読むファイルは pkg/controller、pkg/scheduler、pkg/proxy、pkg/registry/core/pod、
// staging/src/k8s.io/client-go/util/workqueue、staging/src/k8s.io/apiserver/pkg/storage/etcd3、
// vendor/go.etcd.io/etcd/client/v3/kubernetes の下だけなので、sparse checkout でよい。式の型（フィールドが実在するか）は
// 確かめない。式の評価は本物の Delve で確かめる。

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	componentbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	gitbrowser "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestProbesArePlacedInSource(t *testing.T) {
	roots := map[string]string{"kubernetes": os.Getenv("KAIDOKU_K8S_SRC"), "etcd": os.Getenv("KAIDOKU_ETCD_SRC")}
	for repo, root := range roots {
		if root == "" {
			t.Fatalf("set KAIDOKU_K8S_SRC and KAIDOKU_ETCD_SRC (the %s source is missing)", repo)
		}
	}
	files, err := gitbrowser.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := New(files)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, c := range []domain.ComponentName{
		componentbuiltin.Etcd, componentbuiltin.KubeAPIServer, componentbuiltin.KubeControllerManager, componentbuiltin.KubeScheduler,
		componentbuiltin.KubeProxy,
	} {
		root := roots["kubernetes"]
		if c == componentbuiltin.Etcd {
			root = roots["etcd"]
		}
		src := domain.ResolvedSource{Commit: headCommit(t, root), WorkTree: root}
		unplaced, err := catalog.UnplacedFor(ctx, c, src)
		if err != nil {
			t.Fatal(err)
		}
		for _, u := range unplaced {
			t.Errorf("%s: %s is not placed: %s (lines %v, variables %v)", c, u.Probe.ID, u.Reason, u.Lines, u.Variables)
		}
		probes, err := catalog.ProbesFor(ctx, c, src)
		if err != nil {
			t.Fatal(err)
		}
		entries := map[string]bool{}
		for _, p := range probes {
			if p.Point() == domain.ProbeEntry {
				entries[p.Function] = true
			}
		}
		for _, p := range probes {
			if p.Point() == domain.ProbeLine && entries[p.Function] {
				checkNotFirstStatement(t, root, p)
			}
		}
	}
}

func headCommit(t *testing.T, dir string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatalf("read the commit of %s: %v", dir, err)
	}
	return strings.TrimSpace(string(out))
}

// checkNotFirstStatement は、行の定義 p の行が、関数の最初の文でないことを確かめる。
func checkNotFirstStatement(t *testing.T, root string, p domain.Probe) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(p.File)))
	if err != nil {
		t.Fatal(err)
	}
	f, err := parseGo(b)
	if err != nil {
		t.Fatal(err)
	}
	_, recv, fn, _ := splitSymbol(p.Function)
	fd, ok := f.funcIn(recv, fn)
	if !ok {
		t.Fatalf("%s is not declared in %s", p.Function, p.File)
	}
	if len(fd.Body.List) > 0 && f.fset.Position(fd.Body.List[0].Pos()).Line == p.Line {
		t.Errorf("%s: line %d is the first statement of %s, whose entry is also observed", p.ID, p.Line, p.Function)
	}
}
