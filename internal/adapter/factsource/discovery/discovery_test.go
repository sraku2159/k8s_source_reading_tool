package discovery_test

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/factsource/discovery"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/kubeclient/kubeclienttest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func newSource(t *testing.T, kubeconfig string) discovery.Source {
	t.Helper()
	s, err := discovery.New(discovery.Config{Kubeconfig: kubeconfig})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// serverSource は、handler を kube-apiserver とみなす Source を返す。
func serverSource(t *testing.T, handler http.HandlerFunc) (discovery.Source, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	path := filepath.Join(t.TempDir(), "admin.kubeconfig")
	kubeclienttest.WriteKubeconfig(t, path, srv.URL)
	return newSource(t, path), srv
}

func TestContract(t *testing.T) {
	contract.RunFactSource(t, func(t *testing.T) contract.FactSourceFixture {
		return contract.FactSourceFixture{
			Source: newSource(t, kubeclienttest.NewFakeAPIServer(t).Kubeconfig(t)),
			Target: domain.FactTarget{Component: "kube-controller-manager"},
			Present: map[domain.FactKey]string{
				"api:v1":                   "componentstatuses configmaps",
				"api:apps/v1":              "deployments", // deployments/status は入れない
				"api:example.com/v1alpha1": "widgets",
				"openapi:v3":               "",
				"openapi:v2":               "",
			},
			Absent: []domain.FactKey{"api:coordination.k8s.io/v1", "api:v2"},
		}
	})
}

// discovery のない kube-apiserver（v1.0.0 は 404 を返す）では、v1 も「ない」になる。
func TestFactsWithoutDiscovery(t *testing.T) {
	s, _ := serverSource(t, http.NotFound)
	facts, err := s.Facts(t.Context(), domain.FactTarget{}, []domain.FactKey{"api:v1", "api:apps/v1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []domain.FactKey{"api:v1", "api:apps/v1"} {
		if state, detail := facts.State(k); state != domain.FactAbsent {
			t.Errorf("%s = %s %q, want absent", k, state, detail)
		}
	}
}

// 応答しない拡張 API サーバーのグループは、そのグループだけが「分からない」になる。
func TestFactsWithAFailingGroup(t *testing.T) {
	s, _ := serverSource(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/apis/metrics.k8s.io/v1" {
			http.Error(w, "service unavailable", http.StatusServiceUnavailable)
			return
		}
		http.NotFound(w, r)
	})
	facts, err := s.Facts(t.Context(), domain.FactTarget{}, []domain.FactKey{"api:metrics.k8s.io/v1", "api:apps/v1"})
	if err != nil {
		t.Fatal(err)
	}
	if state, reason := facts.State("api:metrics.k8s.io/v1"); state != domain.FactUnknown || !strings.Contains(reason, "metrics.k8s.io/v1") {
		t.Errorf("the failing group = %s %q, want unknown with the group", state, reason)
	}
	if state, _ := facts.State("api:apps/v1"); state != domain.FactAbsent {
		t.Errorf("api:apps/v1 = %s, want absent", state)
	}
}

// 途中で切れても、それまでに分かった事実は返す。
func TestFactsWhenTheConnectionBreaks(t *testing.T) {
	s, _ := serverSource(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/apis/apps/v1" {
			http.NotFound(w, r)
			return
		}
		panic(http.ErrAbortHandler)
	})
	facts, err := s.Facts(t.Context(), domain.FactTarget{}, []domain.FactKey{"api:apps/v1", "api:batch/v1", "api:v1"})
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range map[domain.FactKey]domain.FactState{"api:apps/v1": domain.FactAbsent, "api:batch/v1": domain.FactUnknown, "api:v1": domain.FactUnknown} {
		if state, _ := facts.State(k); state != want {
			t.Errorf("%s = %s, want %s", k, state, want)
		}
	}
}

// /openapi/v3 のない古い kube-apiserver では、v3 が「ない」、v2 が「ある」になる。
func TestFactsWithoutOpenAPIV3(t *testing.T) {
	srv := kubeclienttest.NewFakeAPIServer(t)
	srv.DisableOpenAPIV3()
	facts, err := newSource(t, srv.Kubeconfig(t)).Facts(t.Context(), domain.FactTarget{}, []domain.FactKey{"openapi:v3", "openapi:v2"})
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range map[domain.FactKey]domain.FactState{"openapi:v3": domain.FactAbsent, "openapi:v2": domain.FactPresent} {
		if state, detail := facts.State(k); state != want {
			t.Errorf("%s = %s %q, want %s", k, state, detail, want)
		}
	}
}

// /openapi/v2 もない v1.9 以前の kube-apiserver では、/swagger.json だけが「ある」になる。
func TestFactsOfV1Dot6(t *testing.T) {
	srv := kubeclienttest.NewFakeAPIServer(t)
	srv.BehaveLikeV1Dot6()
	want := map[domain.FactKey]domain.FactState{
		"api:v1": domain.FactPresent, "openapi:v3": domain.FactAbsent, "openapi:v2": domain.FactAbsent, "openapi:swagger.json": domain.FactPresent,
	}
	facts, err := newSource(t, srv.Kubeconfig(t)).Facts(t.Context(), domain.FactTarget{}, slices.Collect(maps.Keys(want)))
	if err != nil {
		t.Fatal(err)
	}
	for k, state := range want {
		if got, detail := facts.State(k); got != state {
			t.Errorf("%s = %s %q, want %s", k, got, detail, state)
		}
	}
}

func TestFactsBadKeys(t *testing.T) {
	s, _ := serverSource(t, http.NotFound)
	keys := []domain.FactKey{"api:/v1", "api:apps/", "api:apps/v1/deployments", "api:apps", "api:coordination.k8s.io", "openapi:v1", "openapi:"}
	facts, err := s.Facts(t.Context(), domain.FactTarget{}, keys)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if state, _ := facts.State(k); state != domain.FactUnknown {
			t.Errorf("%s is %s, want unknown", k, state)
		}
	}
}

// クラスタが動いていなければ、どの事実も調べられないのでエラーにする。
func TestFactsWithoutACluster(t *testing.T) {
	keys := []domain.FactKey{"api:v1"}
	stopped, srv := serverSource(t, http.NotFound)
	srv.Close()
	if _, err := stopped.Facts(t.Context(), domain.FactTarget{}, keys); err == nil {
		t.Error("Facts of a stopped kube-apiserver: no error")
	}
	if _, err := newSource(t, filepath.Join(t.TempDir(), "none")).Facts(t.Context(), domain.FactTarget{}, keys); err == nil {
		t.Error("Facts without a kubeconfig: no error")
	}
	if _, err := discovery.New(discovery.Config{}); err == nil {
		t.Error("New without a kubeconfig: no error")
	}
}
