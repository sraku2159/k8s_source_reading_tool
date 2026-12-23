//go:build gopls

package gopls_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 古い参照先（#805）を、PATH の新しい Go で読めることを、本物のリポジトリで確かめる。PATH の go は gopls.yaml の oldestGo 以降に
// する。作業ツリーを環境変数で渡したものだけ動く。
//
//	git clone --depth 1 --branch v1.20.0 https://github.com/kubernetes/kubernetes ~/src/kubernetes-v1.20.0
//	KAIDOKU_GOPLS=$(go env GOPATH)/bin/gopls KAIDOKU_K8S_V1_20_0=~/src/kubernetes-v1.20.0 \
//	go test -count=1 -timeout 60m -tags gopls -run AcceptanceOld -v ./internal/adapter/codenavigator/gopls/...

// textQuery は、ファイル file の、text を含む最初の行の word で問い合わせ、答えに want（パス）のファイルがあることを確かめる。
type textQuery struct{ kind, file, text, word, want string }

const deploymentController = "pkg/controller/deployment/deployment_controller.go"

var oldKubernetesQueries = []textQuery{
	{"definition", deploymentController, "dc.queue.AddRateLimited(", "AddRateLimited", "staging/src/k8s.io/client-go/util/workqueue/rate_limiting_queue.go"},
	{"implementation", "staging/src/k8s.io/client-go/util/workqueue/rate_limiting_queue.go", "type RateLimitingInterface", "RateLimitingInterface", "staging/src/k8s.io/client-go/util/workqueue/rate_limiting_queue.go"},
	{"incomingCalls", deploymentController, ") syncDeployment(", "syncDeployment", deploymentController},
	{"references", "staging/src/k8s.io/api/apps/v1/types.go", "type Deployment struct", "Deployment", deploymentController},
}

// 説明パネルの「関連」のタブが使う問い合わせ（usecase.NameReferences.Kind）。k8s.io/api のない v1.7 以前では、コントローラーは
// pkg/client の informer を使う（#912）。
var v16KubernetesQueries = []textQuery{
	{"references", "pkg/client/informers/informers_generated/externalversions/extensions/v1beta1/interface.go",
		"Deployments() DeploymentInformer", "Deployments", "cmd/kube-controller-manager/app/extensions.go"},
	{"definition", "pkg/apis/extensions/v1beta1/types.go", "Spec DeploymentSpec", "DeploymentSpec", "pkg/apis/extensions/v1beta1/types.go"},
}

// oldEtcdQueries は、サーバーのパッケージを server（etcd 3.5 では server/、3.4 以前では直下）に置く etcd の問い合わせ。
func oldEtcdQueries(server string) []textQuery {
	txn := server + "mvcc/kvstore_txn.go"
	return []textQuery{
		{"definition", server + "etcdserver/server.go", "s.r.start(", "start", server + "etcdserver/raft.go"},
		{"implementation", server + "mvcc/kv.go", "type KV interface", "KV", server + "mvcc/kvstore.go"},
		{"incomingCalls", txn, ") put(", "put", txn},
		{"references", txn, ") put(", "put", txn},
	}
}

func TestAcceptanceOldSources(t *testing.T) {
	for _, v := range []struct {
		env     string
		queries []textQuery
	}{
		{"KAIDOKU_K8S_V1_25_0", oldKubernetesQueries},
		{"KAIDOKU_K8S_V1_20_0", oldKubernetesQueries},
		{"KAIDOKU_K8S_V1_15_0", oldKubernetesQueries},
		{"KAIDOKU_K8S_V1_6_0", v16KubernetesQueries},
		{"KAIDOKU_ETCD_V3_5_4", oldEtcdQueries("server/")},
		{"KAIDOKU_ETCD_V3_4_13", oldEtcdQueries("")},
		{"KAIDOKU_ETCD_V3_3_10", oldEtcdQueries("")},
	} {
		t.Run(v.env, func(t *testing.T) {
			root := os.Getenv(v.env)
			if root == "" {
				t.Skipf("%s is not set", v.env)
			}
			n := newReal(t, root)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
			defer cancel()
			start := time.Now()
			if err := n.Start(ctx); err != nil {
				t.Fatal(err)
			}
			t.Logf("loaded in %s", time.Since(start).Round(time.Second))
			for _, q := range v.queries {
				start, p := time.Now(), findWord(t, root, q)
				got, err := ask(ctx, n, query{Kind: q.kind, File: p.File, Line: p.Line, Col: p.Column})
				if err != nil {
					t.Errorf("%s of %s: %v", q.kind, q.word, err)
					continue
				}
				t.Logf("%s of %s: %d answers in %s", q.kind, q.word, len(got), time.Since(start).Round(time.Millisecond))
				if !slices.ContainsFunc(got, func(a string) bool { return strings.HasPrefix(a, q.want+":") }) {
					t.Errorf("%s of %s: answers %.10q have no position in %s", q.kind, q.word, got, q.want)
				}
			}
			if tokens, err := n.Tokens(ctx, v.queries[0].file); err != nil || len(tokens) < 100 {
				t.Errorf("Tokens(%s) = %d tokens, %v; want at least 100", v.queries[0].file, len(tokens), err)
			}
		})
	}
}

func findWord(t *testing.T, root string, q textQuery) domain.Position {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(q.file)))
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range strings.Split(string(b), "\n") {
		if at := strings.Index(line, q.text); at >= 0 {
			return domain.Position{File: q.file, Line: i + 1, Column: at + strings.Index(q.text, q.word) + 1}
		}
	}
	t.Fatalf("%q is not in %s", q.text, q.file)
	return domain.Position{}
}
