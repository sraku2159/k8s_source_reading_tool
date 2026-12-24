//go:build gopls

package gopls_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/codenavigator/gopls"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 実験 0006 の受入テストと同じ問い合わせを、本物のリポジトリで投げる。作業ツリーを環境変数で渡したときだけ動く。
//
//	git clone --depth 1 --branch v1.36.0 https://github.com/kubernetes/kubernetes ~/src/kubernetes-v1.36.0
//	git clone --depth 1 --branch v1.37.0 https://github.com/kubernetes/kubernetes ~/src/kubernetes-v1.37.0
//	git clone --depth 1 --branch v1.38.0 https://github.com/kubernetes/kubernetes ~/src/kubernetes-v1.38.0
//	git clone --depth 1 --branch v3.6.8 https://github.com/etcd-io/etcd ~/src/etcd-v3.6.8
//	KAIDOKU_GOPLS=$(go env GOPATH)/bin/gopls \
//	KAIDOKU_K8S_V1_36_0=~/src/kubernetes-v1.36.0 KAIDOKU_K8S_V1_37_0=~/src/kubernetes-v1.37.0 \
//	KAIDOKU_K8S_V1_38_0=~/src/kubernetes-v1.38.0 \
//	KAIDOKU_ETCD=~/src/etcd-v3.6.8 \
//	go test -count=1 -timeout 60m -tags gopls -run Acceptance -v ./internal/adapter/codenavigator/gopls/...
//
// Kubernetes を初めて読み込むときは、gopls が数分と約 4GB のメモリを使う（0006）。

// query は experiments/code-nav/queries*.json の1つの問い合わせ。位置は1から数える行と、1から数えるバイトの列。
type query struct {
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`
	File     string   `json:"file"`
	Line     int      `json:"line"`
	Col      int      `json:"col"`
	Want     []string `json:"want"` // "パス:行"
	Via      []string `json:"via"`
	FollowUp string   `json:"followUp"`
}

func loadQueries(t *testing.T, name string) []query {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "experiments", "code-nav", name))
	if err != nil {
		t.Fatal(err)
	}
	var f struct{ Queries []query }
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	return f.Queries
}

func TestAcceptanceKubernetes(t *testing.T) {
	for _, v := range []struct{ env, queries string }{
		{"KAIDOKU_K8S_V1_36_0", "queries.json"},
		{"KAIDOKU_K8S_V1_37_0", "queries-v1.37.0.json"},
		{"KAIDOKU_K8S_V1_38_0", "queries-v1.38.0.json"},
	} {
		t.Run(v.env, func(t *testing.T) {
			root := os.Getenv(v.env)
			if root == "" {
				t.Skipf("%s is not set", v.env)
			}
			qs := loadQueries(t, v.queries)
			n := newReal(t, root)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
			defer cancel()
			start := time.Now()
			if err := n.Start(ctx); err != nil {
				t.Fatal(err)
			}
			t.Logf("loaded in %s", time.Since(start).Round(time.Second))

			answers := map[string][]string{}
			for _, q := range qs {
				start := time.Now()
				got, err := ask(ctx, n, q)
				if err != nil {
					t.Errorf("%s: %v", q.Name, err)
					continue
				}
				t.Logf("%s: %d answers in %s", q.Name, len(got), time.Since(start).Round(time.Millisecond))
				answers[q.Name] = got
			}
			for _, q := range qs {
				got, ok := answers[q.Name]
				if !ok {
					continue
				}
				for _, w := range q.Want {
					if slices.Contains(got, w) {
						continue
					}
					// incomingCalls に出ない呼び出し元は、Via の位置から FollowUp の問い合わせでたどれればよい（0006）。
					if q.FollowUp != "" && containsAll(got, q.Via) && slices.Contains(answers[q.FollowUp], w) {
						continue
					}
					t.Errorf("%s: answers %v do not contain %s", q.Name, got, w)
				}
			}
		})
	}
}

// etcd はモジュールが分かれていて go.work がない。server のモジュールは replace で ../client/v3 を指すので、
// server から client/v3 へのジャンプは作業ツリーの中に着く。
func TestAcceptanceEtcdAcrossModules(t *testing.T) {
	root := os.Getenv("KAIDOKU_ETCD")
	if root == "" {
		t.Skip("KAIDOKU_ETCD is not set")
	}
	n := newReal(t, root)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	from := domain.Position{File: "server/etcdserver/api/v3discovery/discovery.go", Line: 178, Column: 21} // clientv3.New(*cfg)
	got, err := n.Definition(ctx, from)
	if err != nil {
		t.Fatal(err)
	}
	if want := (domain.Position{File: "client/v3/client.go", Line: 82, Column: 6}); !slices.Contains(got, want) {
		t.Errorf("Definition from %+v = %+v, want %+v", from, got, want)
	}
}

func ask(ctx context.Context, n *gopls.Navigator, q query) ([]string, error) {
	pos := domain.Position{File: q.File, Line: q.Line, Column: q.Col}
	var f func(context.Context, domain.Position) ([]domain.Position, error)
	switch q.Kind {
	case "definition":
		f = n.Definition
	case "implementation":
		f = n.Implementations
	case "references":
		f = n.References
	case "incomingCalls":
		f = n.Callers
	default:
		return nil, fmt.Errorf("unknown kind %q", q.Kind)
	}
	ps, err := f(ctx, pos)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, p := range ps {
		out = append(out, fmt.Sprintf("%s:%d", p.File, p.Line))
	}
	return slices.Compact(out), nil
}

func containsAll(got, want []string) bool {
	for _, w := range want {
		if !slices.Contains(got, w) {
			return false
		}
	}
	return len(want) > 0
}
