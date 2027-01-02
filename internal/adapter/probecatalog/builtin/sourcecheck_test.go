//go:build sourcecheck

package builtin

// 組み込みの定義が、本物の参照先のソースに置けること（UnplacedFor が、同じ処理をする関数がないと分かっている定義
// （missingUntil）だけを返すこと。確かめ方は Catalog と同じ）を確かめる。同じ関数の入口も観測する行の定義は、行が関数の
// 最初の文でないことも確かめる（名前のある戻り値のない関数では、入口と最初の文が同じアドレスになりえて、Delve は同じアドレスに
// 2つを置けない。#88、PR #108）。
//
// 参照先のソースが要るので build tag で分ける。バージョンごとに、タグを取り出した git のリポジトリを渡して動かす。
// 定義はそのリポジトリの HEAD のコミットで ProbesFor から得る。
//
//	KAIDOKU_K8S_SRC=/path/to/kubernetes@v1.36.0 KAIDOKU_ETCD_SRC=/path/to/etcd@v3.6.8 \
//	  go test -count=1 -tags sourcecheck ./internal/adapter/probecatalog/builtin/
//
// etcd のバージョンは、Kubernetes の build/dependencies.yaml の etcd のバージョン（v1.35.0 は 3.6.6、v1.36.0 は 3.6.8、
// v1.37.0 は 3.7.0、v1.38.0 は 3.7.3）。このファイルのない v1.15 以前は、hack/lib/etcd.sh の etcd のバージョン（v1.6.0 は 3.0.17、v1.9.0 は
// 3.1.10、v1.10.0 は 3.1.12、v1.12.0 は 3.2.24、v1.14.0 と v1.15.0 は 3.3.10）。Kubernetes の側で読む
// ファイルは pkg/apis/core、pkg/controller、pkg/scheduler（v1.9 以前は plugin/pkg/scheduler と pkg/api）、pkg/proxy、pkg/registry/core/pod、
// staging/src/k8s.io/client-go/util、staging/src/k8s.io/apimachinery/pkg/runtime/serializer/versioning、staging/src/k8s.io/apiserver/pkg の
// admission と endpoints/handlers と registry/rest と storage/etcd3、vendor/go.etcd.io/etcd/client/v3/kubernetes の下だけなので、sparse checkout でよい。式の型（フィールドが実在するか）は
// 確かめない。式の評価は本物の Delve で確かめる。

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	componentbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	gitbrowser "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// missingUntil は、古いバージョンには同じ処理をする関数がない定義と、その関数があるいちばん古い Kubernetes のマイナー
// バージョン。書いていない定義は、v1.6 から置ける。
var missingUntil = map[domain.ProbeID]int{
	"apiserver-etcd-write": 32, "apiserver-etcd-delete": 32,
	"apiserver-patch-apply": 11, "apiserver-admission-validate": 9, // probes.yaml を参照
	"kcm-consistency-wrote-at": 36, "kcm-replicaset-add-event": 17,
	"kcm-workqueue-merged": 31, "kcm-workqueue-touch": 31, // merged は probes.yaml を参照
	"scheduler-queue-add": 10, "scheduler-bind": 7, "scheduler-scheduling-failure": 14, // probes.yaml を参照
	"scheduler-schedule-one": 36, "scheduler-run-binding-cycle": 36,
	"scheduler-scheduling-cycle": 26, "scheduler-binding-cycle": 26,
	"kube-proxy-iptables-endpoint-rules": 23, "kube-proxy-nftables-endpoint-dnats": 36,
}

// lineMissing は、missingUntil のうち、関数は別の名前であるが、その中に観測する行がない定義。
var lineMissing = map[domain.ProbeID]bool{"kcm-workqueue-merged": true, "kcm-workqueue-touch": true}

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
	minor := kubernetesMinor(t, roots["kubernetes"])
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
			want := domain.UnplacedFunctionMissing
			if lineMissing[u.Probe.ID] {
				want = domain.UnplacedLineNotFound
			}
			if minor >= missingUntil[u.Probe.ID] || u.Reason != want {
				t.Errorf("%s: %s is not placed: %s (lines %v, variables %v)", c, u.Probe.ID, u.Reason, u.Lines, u.Variables)
			}
		}
		probes, err := catalog.ProbesFor(ctx, c, src)
		if err != nil {
			t.Fatal(err)
		}
		for id, since := range missingUntil {
			if minor < since && slices.ContainsFunc(probes, func(p domain.Probe) bool { return p.ID == id }) {
				t.Errorf("%s: %s is placed, but the function was not expected before v1.%d", c, id, since)
			}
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

// kubernetesMinor は、dir の HEAD のタグ（例: v1.36.0）からマイナーバージョンを返す。
func kubernetesMinor(t *testing.T, dir string) int {
	t.Helper()
	out, err := exec.Command("git", "-C", dir, "describe", "--tags", "--exact-match", "HEAD").Output()
	if err != nil {
		t.Fatalf("read the tag of %s: %v", dir, err)
	}
	var minor int
	if _, err := fmt.Sscanf(string(out), "v1.%d.", &minor); err != nil {
		t.Fatalf("read the version from the tag %q: %v", out, err)
	}
	return minor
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
