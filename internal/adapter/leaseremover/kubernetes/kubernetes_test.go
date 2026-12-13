package kubernetes_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/kubeclient/kubeclienttest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/leaseremover/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

var leasesResource = schema.GroupVersionResource{Group: "coordination.k8s.io", Version: "v1", Resource: "leases"}

func TestContractLeaseRemover(t *testing.T) {
	contract.RunLeaseRemover(t, func(t *testing.T) contract.LeaseRemoverFixture {
		srv := newLeaseAPIServer(t)
		return leaseFixture(t, srv.kubeconfig(t), "")
	})
}

// leaseFixture は、kubeconfig のクラスタの Lease を消す契約テストの入力を返す。Lease は、消す実装とは別の
// dynamic client で作り、読む。テストで作った Lease は、終わるときに消す。
func leaseFixture(t *testing.T, kubeconfig, suffix string) contract.LeaseRemoverFixture {
	t.Helper()
	remover, err := kubernetes.NewLeaseRemover(kubernetes.Config{Kubeconfig: kubeconfig})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
	if err != nil {
		t.Fatal(err)
	}
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	leases := func(ref domain.LeaseRef) dynamic.ResourceInterface {
		return dyn.Resource(leasesResource).Namespace(ref.Namespace)
	}
	var mu sync.Mutex
	var created []domain.LeaseRef
	t.Cleanup(func() {
		for _, ref := range created {
			_ = leases(ref).Delete(context.Background(), ref.Name, metav1.DeleteOptions{})
		}
	})
	return contract.LeaseRemoverFixture{
		Remover: remover,
		Put: func(ctx context.Context, ref domain.LeaseRef) {
			u := &unstructured.Unstructured{Object: map[string]any{
				"apiVersion": "coordination.k8s.io/v1",
				"kind":       "Lease",
				"metadata":   map[string]any{"name": ref.Name, "namespace": ref.Namespace},
				"spec":       map[string]any{"holderIdentity": "kaidoku-contract"},
			}}
			if _, err := leases(ref).Create(ctx, u, metav1.CreateOptions{}); err != nil {
				t.Fatalf("create lease %v: %v", ref, err)
			}
			mu.Lock()
			created = append(created, ref)
			mu.Unlock()
		},
		Exists: func(ctx context.Context, ref domain.LeaseRef) bool {
			_, err := leases(ref).Get(ctx, ref.Name, metav1.GetOptions{})
			return err == nil
		},
		Suffix: suffix,
	}
}

// TestLeaseRemoverReportsServerErrors は、404 以外の失敗を誤りとして返すことを確かめる。
func TestLeaseRemoverReportsServerErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		kubeclienttest.WriteStatus(w, http.StatusForbidden, "Forbidden", "leases is forbidden")
	}))
	t.Cleanup(srv.Close)
	path := t.TempDir() + "/admin.kubeconfig"
	kubeclienttest.WriteKubeconfig(t, path, srv.URL)
	r, err := kubernetes.NewLeaseRemover(kubernetes.Config{Kubeconfig: path})
	if err != nil {
		t.Fatal(err)
	}
	err = r.RemoveLease(t.Context(), domain.LeaseRef{Namespace: "kube-system", Name: "kube-controller-manager"})
	if err == nil || errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("RemoveLease with a forbidden answer = %v, want an error from the server", err)
	}
}

func TestLeaseRemoverRefusesInvalidNamesWithoutCallingTheServer(t *testing.T) {
	var calls int
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		calls++
		mu.Unlock()
		kubeclienttest.WriteStatus(w, http.StatusOK, "Success", "")
	}))
	t.Cleanup(srv.Close)
	path := t.TempDir() + "/admin.kubeconfig"
	kubeclienttest.WriteKubeconfig(t, path, srv.URL)
	r, err := kubernetes.NewLeaseRemover(kubernetes.Config{Kubeconfig: path})
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range []domain.LeaseRef{
		{Namespace: "kube-system", Name: "../secrets/x"},
		{Namespace: "kube-system/leases", Name: "x"},
		{Namespace: "Kube-System", Name: "x"},
		{Namespace: "kube-system", Name: "has space"},
	} {
		if err := r.RemoveLease(t.Context(), ref); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("RemoveLease(%+v) = %v, want ErrInvalidArgument", ref, err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if calls != 0 {
		t.Errorf("server was called %d times, want 0", calls)
	}
}

// leaseAPIServer は、どの名前空間の Lease も GET、POST、DELETE できる偽の kube-apiserver。
type leaseAPIServer struct {
	*httptest.Server
	mu     sync.Mutex
	leases map[string]map[string]any
}

func newLeaseAPIServer(t *testing.T) *leaseAPIServer {
	t.Helper()
	s := &leaseAPIServer{leases: map[string]map[string]any{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

func (s *leaseAPIServer) kubeconfig(t *testing.T) string {
	t.Helper()
	path := t.TempDir() + "/admin.kubeconfig"
	kubeclienttest.WriteKubeconfig(t, path, s.URL)
	return path
}

// serve は /apis/coordination.k8s.io/v1/namespaces/<ns>/leases[/<name>] だけに答える。
func (s *leaseAPIServer) serve(w http.ResponseWriter, r *http.Request) {
	rest, ok := strings.CutPrefix(r.URL.Path, "/apis/coordination.k8s.io/v1/namespaces/")
	parts := strings.Split(rest, "/")
	if !ok || len(parts) < 2 || parts[1] != "leases" {
		kubeclienttest.WriteStatus(w, http.StatusNotFound, "NotFound", r.URL.Path)
		return
	}
	ns := parts[0]
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case r.Method == http.MethodPost && len(parts) == 2:
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			kubeclienttest.WriteStatus(w, http.StatusBadRequest, "BadRequest", err.Error())
			return
		}
		name, _ := body["metadata"].(map[string]any)["name"].(string)
		key := ns + "/" + name
		if _, exists := s.leases[key]; exists {
			kubeclienttest.WriteStatus(w, http.StatusConflict, "AlreadyExists", key)
			return
		}
		s.leases[key] = body
		kubeclienttest.WriteJSON(w, http.StatusCreated, body)
	case len(parts) == 3:
		key := ns + "/" + parts[2]
		current, exists := s.leases[key]
		if !exists {
			kubeclienttest.WriteStatus(w, http.StatusNotFound, "NotFound", key)
			return
		}
		switch r.Method {
		case http.MethodGet:
			kubeclienttest.WriteJSON(w, http.StatusOK, current)
		case http.MethodDelete:
			delete(s.leases, key)
			kubeclienttest.WriteJSON(w, http.StatusOK, map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Success"})
		default:
			kubeclienttest.WriteStatus(w, http.StatusMethodNotAllowed, "MethodNotAllowed", r.Method)
		}
	default:
		kubeclienttest.WriteStatus(w, http.StatusMethodNotAllowed, "MethodNotAllowed", r.Method)
	}
}
