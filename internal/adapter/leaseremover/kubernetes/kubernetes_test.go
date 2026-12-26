package kubernetes_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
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

const leaderAnnotation = "control-plane.alpha.kubernetes.io/leader"

// lockManifest は、ref の場所に lock のロックを作る内容と、そのリソースを返す（client-go の resourcelock が作る形）。
func lockManifest(lock contract.LeaderLock, ref domain.LeaseRef) (schema.GroupVersionResource, *unstructured.Unstructured) {
	metadata := map[string]any{"name": ref.Name, "namespace": ref.Namespace}
	if lock == contract.LockLease {
		return schema.GroupVersionResource{Group: "coordination.k8s.io", Version: "v1", Resource: "leases"},
			&unstructured.Unstructured{Object: map[string]any{
				"apiVersion": "coordination.k8s.io/v1", "kind": "Lease", "metadata": metadata,
				"spec": map[string]any{"holderIdentity": "kaidoku-contract"},
			}}
	}
	metadata["annotations"] = map[string]any{leaderAnnotation: `{"holderIdentity":"kaidoku-contract"}`}
	kind := map[contract.LeaderLock]string{contract.LockEndpoints: "Endpoints", "configmaps": "ConfigMap"}[lock]
	return schema.GroupVersionResource{Version: "v1", Resource: string(lock)},
		&unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": kind, "metadata": metadata}}
}

func TestContractLeaseRemover(t *testing.T) {
	contract.RunLeaseRemover(t, func(t *testing.T) contract.LeaseRemoverFixture {
		srv := newLockAPIServer(t)
		return leaseFixture(t, srv.kubeconfig(t), "")
	})
}

// leaseFixture は、kubeconfig のクラスタのロックを消す契約テストの入力を返す。ロックは、消す実装とは別の
// dynamic client で作り、読む。テストで作ったものは、終わるときに消す。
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
	return contract.LeaseRemoverFixture{
		Remover: remover,
		Put: func(ctx context.Context, lock contract.LeaderLock, ref domain.LeaseRef) {
			gvr, manifest := lockManifest(lock, ref)
			locks := dyn.Resource(gvr).Namespace(ref.Namespace)
			if _, err := locks.Create(ctx, manifest, metav1.CreateOptions{}); err != nil {
				t.Fatalf("create %s %v: %v", lock, ref, err)
			}
			t.Cleanup(func() { _ = locks.Delete(context.Background(), ref.Name, metav1.DeleteOptions{}) })
		},
		Exists: func(ctx context.Context, lock contract.LeaderLock, ref domain.LeaseRef) bool {
			gvr, _ := lockManifest(lock, ref)
			_, err := dyn.Resource(gvr).Namespace(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
			return err == nil
		},
		Suffix: suffix,
	}
}

// TestLeaseRemoverReportsServerErrors は、404 以外の失敗をエラーとして返すことを確かめる。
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

// kcmRef は、kube-controller-manager のロックの場所。
var kcmRef = domain.LeaseRef{Namespace: "kube-system", Name: "kube-controller-manager"}

func newRemover(t *testing.T, srv *lockAPIServer) *kubernetes.LeaseRemover {
	t.Helper()
	r, err := kubernetes.NewLeaseRemover(kubernetes.Config{Kubeconfig: srv.kubeconfig(t)})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestRemovesConfigMapLock は、--leader-elect-resource-lock=configmaps のロックも消すことを確かめる。
func TestRemovesConfigMapLock(t *testing.T) {
	srv := newLockAPIServer(t)
	_, manifest := lockManifest("configmaps", kcmRef)
	srv.put("api/v1/namespaces/kube-system/configmaps", manifest.Object)
	if err := newRemover(t, srv).RemoveLease(t.Context(), kcmRef); err != nil {
		t.Fatal(err)
	}
	if got := srv.paths(); len(got) != 0 {
		t.Errorf("objects after RemoveLease = %q, want none", got)
	}
}

// TestKeepsObjectsWithoutTheLeaderAnnotation は、同じ名前でも、ロックでない Endpoints と ConfigMap を残すことを
// 確かめる（例: kube-controller-manager を監視するための Service の Endpoints）。
func TestKeepsObjectsWithoutTheLeaderAnnotation(t *testing.T) {
	srv := newLockAPIServer(t)
	want := []string{"api/v1/namespaces/kube-system/configmaps/kube-controller-manager", "api/v1/namespaces/kube-system/endpoints/kube-controller-manager"}
	for _, resource := range []string{"configmaps", "endpoints"} {
		srv.put("api/v1/namespaces/kube-system/"+resource, map[string]any{"metadata": map[string]any{
			"name": kcmRef.Name, "namespace": kcmRef.Namespace, "annotations": map[string]any{"example.com/owner": "monitoring"},
		}})
	}
	if err := newRemover(t, srv).RemoveLease(t.Context(), kcmRef); err != nil {
		t.Fatal(err)
	}
	if got := srv.paths(); !slices.Equal(got, want) {
		t.Errorf("objects after RemoveLease = %q, want %q", got, want)
	}
}

// TestRemovesTheOtherLocksAfterAFailure は、Lease を消せなくても Endpoints のロックは消し、エラーを返すことを確かめる。
func TestRemovesTheOtherLocksAfterAFailure(t *testing.T) {
	srv := newLockAPIServer(t)
	srv.forbidden = "apis/coordination.k8s.io/"
	_, manifest := lockManifest(contract.LockEndpoints, kcmRef)
	srv.put("api/v1/namespaces/kube-system/endpoints", manifest.Object)
	if err := newRemover(t, srv).RemoveLease(t.Context(), kcmRef); err == nil || !strings.Contains(err.Error(), "leases") {
		t.Errorf("RemoveLease = %v, want an error about leases", err)
	}
	if got := srv.paths(); len(got) != 0 {
		t.Errorf("objects after RemoveLease = %q, want none", got)
	}
}

// lockAPIServer は、どの名前空間の Lease、Endpoints、ConfigMap も GET、POST、DELETE できるフェイクの kube-apiserver。
// DELETE では、前提の UID が違えば 409 を返す。
type lockAPIServer struct {
	*httptest.Server
	// forbidden で始まるパスには 403 を返す。空なら返さない。
	forbidden string

	mu      sync.Mutex
	objects map[string]map[string]any // 値はオブジェクト。キーは先頭の / を除いたパス。
}

func newLockAPIServer(t *testing.T) *lockAPIServer {
	t.Helper()
	s := &lockAPIServer{objects: map[string]map[string]any{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

func (s *lockAPIServer) kubeconfig(t *testing.T) string {
	t.Helper()
	path := t.TempDir() + "/admin.kubeconfig"
	kubeclienttest.WriteKubeconfig(t, path, s.URL)
	return path
}

// put は、collection（例: api/v1/namespaces/kube-system/endpoints）に object を UID を付けて置く。もうあれば false を返す。
func (s *lockAPIServer) put(collection string, object map[string]any) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	metadata := object["metadata"].(map[string]any)
	path := collection + "/" + metadata["name"].(string)
	if _, exists := s.objects[path]; exists {
		return false
	}
	metadata["uid"] = "uid-" + path
	s.objects[path] = object
	return true
}

// paths は、残っているオブジェクトのパスを並べて返す。
func (s *lockAPIServer) paths() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Sorted(maps.Keys(s.objects))
}

var lockPath = regexp.MustCompile(`^(api/v1/namespaces/[^/]+/(endpoints|configmaps)|apis/coordination\.k8s\.io/v1/namespaces/[^/]+/leases)(/[^/]+)?$`)

func (s *lockAPIServer) serve(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/")
	m := lockPath.FindStringSubmatch(path)
	switch {
	case s.forbidden != "" && strings.HasPrefix(path, s.forbidden):
		kubeclienttest.WriteStatus(w, http.StatusForbidden, "Forbidden", path)
	case m == nil:
		kubeclienttest.WriteStatus(w, http.StatusNotFound, "NotFound", path)
	case r.Method == http.MethodPost && m[3] == "":
		var object map[string]any
		if err := json.NewDecoder(r.Body).Decode(&object); err != nil {
			kubeclienttest.WriteStatus(w, http.StatusBadRequest, "BadRequest", err.Error())
			return
		}
		if !s.put(path, object) {
			kubeclienttest.WriteStatus(w, http.StatusConflict, "AlreadyExists", path)
			return
		}
		kubeclienttest.WriteJSON(w, http.StatusCreated, object)
	case m[3] != "":
		s.serveObject(w, r, path)
	default:
		kubeclienttest.WriteStatus(w, http.StatusMethodNotAllowed, "MethodNotAllowed", r.Method)
	}
}

func (s *lockAPIServer) serveObject(w http.ResponseWriter, r *http.Request, path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	object, exists := s.objects[path]
	switch {
	case !exists:
		kubeclienttest.WriteStatus(w, http.StatusNotFound, "NotFound", path)
	case r.Method == http.MethodGet:
		kubeclienttest.WriteJSON(w, http.StatusOK, object)
	case r.Method == http.MethodDelete:
		var opts metav1.DeleteOptions
		if err := json.NewDecoder(r.Body).Decode(&opts); err != nil && !errors.Is(err, io.EOF) {
			kubeclienttest.WriteStatus(w, http.StatusBadRequest, "BadRequest", err.Error())
			return
		}
		uid := object["metadata"].(map[string]any)["uid"]
		if p := opts.Preconditions; p != nil && p.UID != nil && string(*p.UID) != uid {
			kubeclienttest.WriteStatus(w, http.StatusConflict, "Conflict", path)
			return
		}
		delete(s.objects, path)
		kubeclienttest.WriteJSON(w, http.StatusOK, map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Success"})
	default:
		kubeclienttest.WriteStatus(w, http.StatusMethodNotAllowed, "MethodNotAllowed", r.Method)
	}
}
