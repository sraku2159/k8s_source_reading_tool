package kubernetes_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/kubeclient/kubeclienttest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/nodesimulator/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
)

var (
	nodesResource  = schema.GroupVersionResource{Version: "v1", Resource: "nodes"}
	leasesResource = schema.GroupVersionResource{Group: "coordination.k8s.io", Version: "v1", Resource: "leases"}
)

func TestContractNodeSimulator(t *testing.T) {
	contract.RunNodeSimulator(t, func(t *testing.T) contract.NodeSimulatorFixture {
		srv := newNodeAPIServer(t)
		return nodeFixture(t, srv.kubeconfig(t), kubernetes.DefaultNodeName)
	})
}

// nodeFixture は、kubeconfig のクラスタで name の Node を模擬する契約テストの入力を返す。Node の状態は、
// 模擬の実装とは別の dynamic client で読み書きする。
func nodeFixture(t *testing.T, kubeconfig, name string) contract.NodeSimulatorFixture {
	t.Helper()
	sim, err := kubernetes.NewNodeSimulator(kubernetes.NodeSimulatorConfig{Config: kubernetes.Config{Kubeconfig: kubeconfig}, NodeName: name})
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
	nodes := dyn.Resource(nodesResource)
	leases := dyn.Resource(leasesResource).Namespace("kube-node-lease")
	remove := func(ctx context.Context) {
		_ = nodes.Delete(ctx, name, metav1.DeleteOptions{})
		_ = leases.Delete(ctx, name, metav1.DeleteOptions{})
	}
	t.Cleanup(func() { remove(context.Background()) })
	return contract.NodeSimulatorFixture{
		Simulator: sim,
		Observe: func(ctx context.Context) (contract.NodeObservation, bool) {
			node, err := nodes.Get(ctx, name, metav1.GetOptions{})
			if err != nil {
				return contract.NodeObservation{}, false
			}
			var obs contract.NodeObservation
			obs.Ready = readyStatus(node) == "True"
			alloc, _, _ := unstructured.NestedStringMap(node.Object, "status", "allocatable")
			obs.Schedulable = alloc["pods"] != "" && alloc["cpu"] != "" && alloc["memory"] != ""
			if lease, err := leases.Get(ctx, name, metav1.GetOptions{}); err == nil {
				renew, _, _ := unstructured.NestedString(lease.Object, "spec", "renewTime")
				obs.LeaseRenewed, _ = time.Parse(time.RFC3339Nano, renew)
			}
			return obs, true
		},
		MarkNotReady: func(ctx context.Context) {
			node, err := nodes.Get(ctx, name, metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			conds, _, _ := unstructured.NestedSlice(node.Object, "status", "conditions")
			for _, c := range conds {
				if m := c.(map[string]any); m["type"] == "Ready" {
					m["status"], m["reason"] = "Unknown", "NodeStatusUnknown"
				}
			}
			if err := unstructured.SetNestedSlice(node.Object, conds, "status", "conditions"); err != nil {
				t.Fatal(err)
			}
			if _, err := nodes.UpdateStatus(ctx, node, metav1.UpdateOptions{}); err != nil {
				t.Fatal(err)
			}
		},
		Remove: remove,
	}
}

func readyStatus(node *unstructured.Unstructured) string {
	conds, _, _ := unstructured.NestedSlice(node.Object, "status", "conditions")
	for _, c := range conds {
		if m, ok := c.(map[string]any); ok && m["type"] == "Ready" {
			s, _ := m["status"].(string)
			return s
		}
	}
	return ""
}

// 模擬の処理は、Node と Lease のほかには書き込まず、2回目からは Node の GET と Lease の PUT だけになる。
func TestNodeSimulatorRequests(t *testing.T) {
	srv := newNodeAPIServer(t)
	sim, err := kubernetes.NewNodeSimulator(kubernetes.NodeSimulatorConfig{Config: kubernetes.Config{Kubeconfig: srv.kubeconfig(t)}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err := sim.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	first := srv.takeRequests()
	want := []string{
		"GET /api/v1/nodes/kaidoku-node-0",
		"POST /api/v1/nodes",
		"GET /apis/coordination.k8s.io/v1/namespaces/kube-node-lease/leases/kaidoku-node-0",
		"POST /apis/coordination.k8s.io/v1/namespaces/kube-node-lease/leases",
	}
	if strings.Join(first, "\n") != strings.Join(want, "\n") {
		t.Errorf("first Sync requests:\n%s\nwant:\n%s", strings.Join(first, "\n"), strings.Join(want, "\n"))
	}
	if err := sim.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	want = []string{
		"GET /api/v1/nodes/kaidoku-node-0",
		"PUT /apis/coordination.k8s.io/v1/namespaces/kube-node-lease/leases/kaidoku-node-0",
	}
	if got := srv.takeRequests(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("second Sync requests:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// ほかが Lease を書き換えて競合したら、読み直して更新し直す。
func TestNodeSimulatorRetriesLeaseConflict(t *testing.T) {
	srv := newNodeAPIServer(t)
	sim, err := kubernetes.NewNodeSimulator(kubernetes.NodeSimulatorConfig{Config: kubernetes.Config{Kubeconfig: srv.kubeconfig(t)}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err := sim.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	srv.bump(leaseKey(kubernetes.DefaultNodeName))
	srv.takeRequests()
	if err := sim.Sync(ctx); err != nil {
		t.Fatalf("Sync after a conflicting write: %v", err)
	}
	want := []string{
		"GET /api/v1/nodes/kaidoku-node-0",
		"PUT /apis/coordination.k8s.io/v1/namespaces/kube-node-lease/leases/kaidoku-node-0",
		"GET /apis/coordination.k8s.io/v1/namespaces/kube-node-lease/leases/kaidoku-node-0",
		"PUT /apis/coordination.k8s.io/v1/namespaces/kube-node-lease/leases/kaidoku-node-0",
	}
	if got := srv.takeRequests(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("requests:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// kube-apiserver が答えなければ誤りを返す。
func TestNodeSimulatorUnreachable(t *testing.T) {
	srv := newNodeAPIServer(t)
	kubeconfig := srv.kubeconfig(t)
	srv.Close()
	sim, err := kubernetes.NewNodeSimulator(kubernetes.NodeSimulatorConfig{Config: kubernetes.Config{Kubeconfig: kubeconfig, Timeout: time.Second}})
	if err != nil {
		t.Fatal(err)
	}
	if err := sim.Sync(t.Context()); err == nil {
		t.Error("Sync against a stopped server succeeded")
	}
}

// IP と Pod の IP の範囲があれば、作る Node の status.addresses と spec.podCIDR に書き、2回目からは書き込まない。
func TestNodeSimulatorWritesAddressesAndPodCIDR(t *testing.T) {
	srv := newNodeAPIServer(t)
	sim := nodeSimulatorWith(t, srv, "192.168.107.5", "10.244.0.0/24")
	ctx := t.Context()
	if err := sim.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	checkNodeFacts(t, srv, "192.168.107.5", "10.244.0.0/24")
	srv.takeRequests()
	if err := sim.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"GET /api/v1/nodes/kaidoku-node-0",
		"PUT /apis/coordination.k8s.io/v1/namespaces/kube-node-lease/leases/kaidoku-node-0",
	}
	if got := srv.takeRequests(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("second Sync requests:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// IP と Pod の IP の範囲を持たない Node がすでにあれば、spec と status に書き足す。
func TestNodeSimulatorFillsExistingNode(t *testing.T) {
	srv := newNodeAPIServer(t)
	ctx := t.Context()
	if err := nodeSimulatorWith(t, srv, "", "").Sync(ctx); err != nil {
		t.Fatal(err)
	}
	srv.takeRequests()
	if err := nodeSimulatorWith(t, srv, "192.168.107.5", "10.244.0.0/24").Sync(ctx); err != nil {
		t.Fatal(err)
	}
	checkNodeFacts(t, srv, "192.168.107.5", "10.244.0.0/24")
	got := strings.Join(srv.takeRequests(), "\n")
	for _, req := range []string{"PUT /api/v1/nodes/kaidoku-node-0", "PUT /api/v1/nodes/kaidoku-node-0/status"} {
		if !strings.Contains(got, req+"\n") {
			t.Errorf("requests:\n%s\nwant %q among them", got, req)
		}
	}
}

// spec.podCIDR は変えられないので、すでに書いてある Node の範囲は書き換えない。IP は新しいものに直す。
func TestNodeSimulatorKeepsPodCIDR(t *testing.T) {
	srv := newNodeAPIServer(t)
	ctx := t.Context()
	if err := nodeSimulatorWith(t, srv, "192.168.107.5", "10.244.0.0/24").Sync(ctx); err != nil {
		t.Fatal(err)
	}
	srv.takeRequests()
	if err := nodeSimulatorWith(t, srv, "192.168.107.6", "10.244.1.0/24").Sync(ctx); err != nil {
		t.Fatal(err)
	}
	checkNodeFacts(t, srv, "192.168.107.6", "10.244.0.0/24")
	if got := strings.Join(srv.takeRequests(), "\n"); strings.Contains(got, "PUT /api/v1/nodes/kaidoku-node-0\n") {
		t.Errorf("requests:\n%s\nwant no update of the node's spec", got)
	}
}

func nodeSimulatorWith(t *testing.T, srv *nodeAPIServer, ip, podCIDR string) *kubernetes.NodeSimulator {
	t.Helper()
	sim, err := kubernetes.NewNodeSimulator(kubernetes.NodeSimulatorConfig{
		Config:     kubernetes.Config{Kubeconfig: srv.kubeconfig(t)},
		InternalIP: ip,
		PodCIDR:    podCIDR,
	})
	if err != nil {
		t.Fatal(err)
	}
	return sim
}

// checkNodeFacts は、偽の kube-apiserver にある Node の InternalIP、Hostname、spec.podCIDR、spec.podCIDRs を確かめる。
func checkNodeFacts(t *testing.T, srv *nodeAPIServer, ip, podCIDR string) {
	t.Helper()
	srv.mu.Lock()
	node := &unstructured.Unstructured{Object: srv.objects["nodes/"+kubernetes.DefaultNodeName]}
	srv.mu.Unlock()
	addrs, _, _ := unstructured.NestedSlice(node.Object, "status", "addresses")
	got := map[string]string{}
	for _, a := range addrs {
		m := a.(map[string]any)
		got[m["type"].(string)] = m["address"].(string)
	}
	if got["InternalIP"] != ip || got["Hostname"] != kubernetes.DefaultNodeName || len(got) != 2 {
		t.Errorf("status.addresses = %v, want InternalIP %s and Hostname %s", got, ip, kubernetes.DefaultNodeName)
	}
	cidr, _, _ := unstructured.NestedString(node.Object, "spec", "podCIDR")
	cidrs, _, _ := unstructured.NestedStringSlice(node.Object, "spec", "podCIDRs")
	if cidr != podCIDR || len(cidrs) != 1 || cidrs[0] != podCIDR {
		t.Errorf("spec.podCIDR = %q, spec.podCIDRs = %v, want %s", cidr, cidrs, podCIDR)
	}
}

// nodeAPIServer は、Node（nodes と nodes/status）と Node の Lease だけを持つ、kube-apiserver の偽物。
// resourceVersion が古い PUT には 409 を返す。
type nodeAPIServer struct {
	*httptest.Server
	mu       sync.Mutex
	objects  map[string]map[string]any
	rv       int
	requests []string
}

func newNodeAPIServer(t *testing.T) *nodeAPIServer {
	t.Helper()
	s := &nodeAPIServer{objects: map[string]map[string]any{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

func (s *nodeAPIServer) kubeconfig(t *testing.T) string {
	t.Helper()
	path := t.TempDir() + "/admin.kubeconfig"
	kubeclienttest.WriteKubeconfig(t, path, s.URL)
	return path
}

func (s *nodeAPIServer) takeRequests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.requests
	s.requests = nil
	return out
}

// bump は、key のオブジェクトの resourceVersion を進める（ほかが書き換えたときの模擬）。
func (s *nodeAPIServer) bump(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rv++
	s.objects[key]["metadata"].(map[string]any)["resourceVersion"] = strconv.Itoa(s.rv)
}

func leaseKey(name string) string { return "leases/" + name }

const (
	nodesPath  = "/api/v1/nodes"
	leasesPath = "/apis/coordination.k8s.io/v1/namespaces/kube-node-lease/leases"
)

func (s *nodeAPIServer) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, r.Method+" "+r.URL.Path)
	var kind, name string
	status := false
	switch p := r.URL.Path; {
	case strings.HasPrefix(p, nodesPath):
		kind, name = "nodes", strings.TrimPrefix(strings.TrimPrefix(p, nodesPath), "/")
		if n, ok := strings.CutSuffix(name, "/status"); ok {
			name, status = n, true
		}
	case strings.HasPrefix(p, leasesPath):
		kind, name = "leases", strings.TrimPrefix(strings.TrimPrefix(p, leasesPath), "/")
	default:
		kubeclienttest.WriteStatus(w, http.StatusNotFound, "NotFound", p)
		return
	}
	var body map[string]any
	if r.Method == http.MethodPost || r.Method == http.MethodPut {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			kubeclienttest.WriteStatus(w, http.StatusBadRequest, "BadRequest", err.Error())
			return
		}
		if r.Method == http.MethodPost {
			name, _ = body["metadata"].(map[string]any)["name"].(string)
		}
	}
	key := kind + "/" + name
	current, exists := s.objects[key]
	switch r.Method {
	case http.MethodGet:
		if !exists {
			kubeclienttest.WriteStatus(w, http.StatusNotFound, "NotFound", key)
			return
		}
		kubeclienttest.WriteJSON(w, http.StatusOK, current)
	case http.MethodPost:
		if exists {
			kubeclienttest.WriteStatus(w, http.StatusConflict, "AlreadyExists", key)
			return
		}
		s.rv++
		body["metadata"].(map[string]any)["resourceVersion"] = strconv.Itoa(s.rv)
		s.objects[key] = body
		kubeclienttest.WriteJSON(w, http.StatusCreated, body)
	case http.MethodPut:
		if !exists {
			kubeclienttest.WriteStatus(w, http.StatusNotFound, "NotFound", key)
			return
		}
		if got := body["metadata"].(map[string]any)["resourceVersion"]; got != nil && got != current["metadata"].(map[string]any)["resourceVersion"] {
			kubeclienttest.WriteStatus(w, http.StatusConflict, "Conflict", key+": the object has been modified")
			return
		}
		if status {
			// status のサブリソースは status だけを書き換える。
			next := map[string]any{}
			for k, v := range current {
				next[k] = v
			}
			next["status"] = body["status"]
			body = next
		}
		s.rv++
		meta := map[string]any{}
		for k, v := range body["metadata"].(map[string]any) {
			meta[k] = v
		}
		meta["resourceVersion"] = strconv.Itoa(s.rv)
		body["metadata"] = meta
		s.objects[key] = body
		kubeclienttest.WriteJSON(w, http.StatusOK, body)
	case http.MethodDelete:
		if !exists {
			kubeclienttest.WriteStatus(w, http.StatusNotFound, "NotFound", key)
			return
		}
		delete(s.objects, key)
		kubeclienttest.WriteJSON(w, http.StatusOK, current)
	default:
		kubeclienttest.WriteStatus(w, http.StatusMethodNotAllowed, "MethodNotAllowed", r.Method)
	}
}
