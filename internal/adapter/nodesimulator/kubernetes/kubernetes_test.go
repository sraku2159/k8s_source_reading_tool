package kubernetes_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/util/retry"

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

// Node の Lease を置けないクラスタ（v1.13 以前など）でも、同じ契約を満たす。
func TestContractNodeSimulatorWithoutLeases(t *testing.T) {
	for _, tt := range withoutLeases {
		t.Run(tt.name, func(t *testing.T) {
			contract.RunNodeSimulator(t, func(t *testing.T) contract.NodeSimulatorFixture {
				srv := newNodeAPIServer(t)
				srv.setLeases(tt.leases)
				return nodeFixture(t, srv.kubeconfig(t), kubernetes.DefaultNodeName)
			})
		})
	}
}

// withoutLeases は、Node の Lease を置けないクラスタの、2つの答え方。
var withoutLeases = []struct {
	name   string
	leases leaseSupport
}{
	{"no lease API", noLeaseAPI},
	{"no kube-node-lease namespace", noLeaseNamespace},
}

// tickingClock は、呼ぶたびに1秒進む時計。Ready の lastHeartbeatTime は秒までしか残らないので、続けて呼ぶ Sync の
// 時刻を見分けられるようにする。
func tickingClock() func() time.Time {
	start := time.Now()
	var n atomic.Int64
	return func() time.Time { return start.Add(time.Duration(n.Add(1)) * time.Second) }
}

// nodeFixture は、kubeconfig のクラスタで name の Node を模擬する契約テストの入力を返す。Node の状態は、
// 模擬の実装とは別の dynamic client で読み書きする。
func nodeFixture(t *testing.T, kubeconfig, name string) contract.NodeSimulatorFixture {
	t.Helper()
	sim, err := kubernetes.NewNodeSimulator(kubernetes.NodeSimulatorConfig{Config: kubernetes.Config{Kubeconfig: kubeconfig}, NodeName: name, Now: tickingClock()})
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
			conds := nodeConditions(node)
			obs.Ready = conds["Ready"].status == "True"
			alloc, _, _ := unstructured.NestedStringMap(node.Object, "status", "allocatable")
			// v1.6 の kube-scheduler は、OutOfDisk が False でない Node に割り当てない。
			disk, ok := conds["OutOfDisk"]
			obs.Schedulable = alloc["pods"] != "" && alloc["cpu"] != "" && alloc["memory"] != "" && (!ok || disk.status == "False")
			heartbeat := conds["Ready"].heartbeat
			if lease, err := leases.Get(ctx, name, metav1.GetOptions{}); err == nil {
				heartbeat, _, _ = unstructured.NestedString(lease.Object, "spec", "renewTime")
			}
			obs.Heartbeat, _ = time.Parse(time.RFC3339Nano, heartbeat)
			return obs, true
		},
		MarkNotReady: func(ctx context.Context) {
			// 本物のクラスタでは、作ったばかりの Node に kube-controller-manager も書き込むので、競合したらやり直す。
			if err := retry.RetryOnConflict(retry.DefaultRetry, func() error { return markNotReady(ctx, nodes, name) }); err != nil {
				t.Fatal(err)
			}
		},
		Remove: remove,
	}
}

// markNotReady は、node lifecycle controller と同じく、Ready を Unknown にし、OutOfDisk を足して Unknown にする
// （足す condition はバージョンで違う。OutOfDisk は v1.6 の kube-scheduler が見る）。
func markNotReady(ctx context.Context, nodes dynamic.ResourceInterface, name string) error {
	node, err := nodes.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	conds, _, _ := unstructured.NestedSlice(node.Object, "status", "conditions")
	for _, c := range conds {
		if m := c.(map[string]any); m["type"] == "Ready" {
			m["status"], m["reason"] = "Unknown", "NodeStatusUnknown"
		}
	}
	conds = append(conds, map[string]any{"type": "OutOfDisk", "status": "Unknown", "reason": "NodeStatusNeverUpdated"})
	if err := unstructured.SetNestedSlice(node.Object, conds, "status", "conditions"); err != nil {
		return err
	}
	_, err = nodes.UpdateStatus(ctx, node, metav1.UpdateOptions{})
	return err
}

type nodeCondition struct{ status, heartbeat string }

func nodeConditions(node *unstructured.Unstructured) map[string]nodeCondition {
	conds, _, _ := unstructured.NestedSlice(node.Object, "status", "conditions")
	out := map[string]nodeCondition{}
	for _, c := range conds {
		m, ok := c.(map[string]any)
		if !ok {
			continue
		}
		kind, _ := m["type"].(string)
		status, _ := m["status"].(string)
		heartbeat, _ := m["lastHeartbeatTime"].(string)
		out[kind] = nodeCondition{status: status, heartbeat: heartbeat}
	}
	return out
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
		"GET /apis/coordination.k8s.io/v1/namespaces/kube-node-lease/leases/kaidoku-node-0",
		"POST /apis/coordination.k8s.io/v1/namespaces/kube-node-lease/leases",
		"GET /api/v1/nodes/kaidoku-node-0",
		"POST /api/v1/nodes",
	}
	if strings.Join(first, "\n") != strings.Join(want, "\n") {
		t.Errorf("first Sync requests:\n%s\nwant:\n%s", strings.Join(first, "\n"), strings.Join(want, "\n"))
	}
	if err := sim.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	want = []string{
		"PUT /apis/coordination.k8s.io/v1/namespaces/kube-node-lease/leases/kaidoku-node-0",
		"GET /api/v1/nodes/kaidoku-node-0",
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
		"PUT /apis/coordination.k8s.io/v1/namespaces/kube-node-lease/leases/kaidoku-node-0",
		"GET /apis/coordination.k8s.io/v1/namespaces/kube-node-lease/leases/kaidoku-node-0",
		"PUT /apis/coordination.k8s.io/v1/namespaces/kube-node-lease/leases/kaidoku-node-0",
		"GET /api/v1/nodes/kaidoku-node-0",
	}
	if got := srv.takeRequests(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("requests:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// kube-controller-manager などが先に Node を書き換えて競合したら、読み直して書き直す。
func TestNodeSimulatorRetriesNodeConflict(t *testing.T) {
	srv := newNodeAPIServer(t)
	srv.setLeases(noLeaseAPI)
	sim := nodeSimulatorWith(t, srv, "", "")
	if err := sim.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	srv.takeRequests()
	srv.conflictOnce()
	if err := sim.Sync(t.Context()); err != nil {
		t.Fatalf("Sync after a conflicting write: %v", err)
	}
	puts := 0
	for _, r := range srv.takeRequests() {
		if r == "PUT /api/v1/nodes/kaidoku-node-0/status" {
			puts++
		}
	}
	if puts != 2 {
		t.Errorf("%d writes to the node's status, want 2 (one conflict and one retry)", puts)
	}
}

// どちらで生存を伝えるかは、クラスタの答えで毎回決める。起動の途中で kube-node-lease 名前空間ができたら Lease に移り、
// 古いバージョンに替えて Lease の API がなくなったら Node の status に移る。
func TestNodeSimulatorFollowsLeaseSupport(t *testing.T) {
	srv := newNodeAPIServer(t)
	sim, err := kubernetes.NewNodeSimulator(kubernetes.NodeSimulatorConfig{Config: kubernetes.Config{Kubeconfig: srv.kubeconfig(t)}, Now: tickingClock()})
	if err != nil {
		t.Fatal(err)
	}
	const (
		statusPut = "PUT /api/v1/nodes/kaidoku-node-0/status"
		leasePost = "POST /apis/coordination.k8s.io/v1/namespaces/kube-node-lease/leases"
		leasePut  = "PUT /apis/coordination.k8s.io/v1/namespaces/kube-node-lease/leases/kaidoku-node-0"
	)
	steps := []struct {
		name       string
		leases     leaseSupport
		wantLast   string // Lease への最後の書き込み
		wantStatus bool   // Node の status にも書き込むか
	}{
		{"node created", noLeaseNamespace, leasePost, false},
		{"no namespace yet", noLeaseNamespace, leasePost, true},
		{"namespace created", leasesServed, leasePost, false},
		{"lease held", leasesServed, leasePut, false},
		{"older cluster", noLeaseAPI, leasePost, true},
	}
	for _, step := range steps {
		srv.setLeases(step.leases)
		srv.takeRequests()
		if err := sim.Sync(t.Context()); err != nil {
			t.Fatalf("%s: Sync: %v", step.name, err)
		}
		got := srv.takeRequests()
		if slices.Contains(got, statusPut) != step.wantStatus {
			t.Errorf("%s: requests:\n%s\nwant a write to the node's status: %v", step.name, strings.Join(got, "\n"), step.wantStatus)
		}
		last := ""
		for _, r := range got {
			if r == leasePost || r == leasePut {
				last = r
			}
		}
		if last != step.wantLast {
			t.Errorf("%s: last write to the lease is %q, want %q", step.name, last, step.wantLast)
		}
	}
}

// kube-apiserver が答えなければエラーを返す。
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
		"PUT /apis/coordination.k8s.io/v1/namespaces/kube-node-lease/leases/kaidoku-node-0",
		"GET /api/v1/nodes/kaidoku-node-0",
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
	got := srv.takeRequests()
	for _, req := range []string{"PUT /api/v1/nodes/kaidoku-node-0", "PUT /api/v1/nodes/kaidoku-node-0/status"} {
		if !slices.Contains(got, req) {
			t.Errorf("requests:\n%s\nwant %q among them", strings.Join(got, "\n"), req)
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
	if got := srv.takeRequests(); slices.Contains(got, "PUT /api/v1/nodes/kaidoku-node-0") {
		t.Errorf("requests:\n%s\nwant no update of the node's spec", strings.Join(got, "\n"))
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

// checkNodeFacts は、フェイクの kube-apiserver にある Node の InternalIP、Hostname、spec.podCIDR、spec.podCIDRs を確かめる。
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

// nodeAPIServer は、Node（nodes と nodes/status）と Node の Lease だけを持つ、kube-apiserver のフェイク。
// resourceVersion が古い PUT には 409 を返す。
type nodeAPIServer struct {
	*httptest.Server
	mu       sync.Mutex
	objects  map[string]map[string]any
	rv       int
	requests []string
	leases   leaseSupport
	// conflict なら、次の nodes/status の PUT の前に、ほかが Node を書き換えたことにする。
	conflict bool
}

func (s *nodeAPIServer) conflictOnce() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.conflict = true
}

// leaseSupport は、フェイクの kube-apiserver の、Node の Lease への答え方。
type leaseSupport int

const (
	// leasesServed は、Lease を置ける（v1.14 から）。
	leasesServed leaseSupport = iota
	// noLeaseAPI は、Lease の API がない（v1.13 以前）。パスが見つからないという、Status でない 404 を返す。
	noLeaseAPI
	// noLeaseNamespace は、Lease の API はあるが、kube-node-lease 名前空間がない。読むと Lease が、作ると名前空間が
	// ないという 404 を返す。
	noLeaseNamespace
)

// setLeases は、Lease への答え方を変える。
func (s *nodeAPIServer) setLeases(l leaseSupport) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.leases = l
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
	case strings.HasPrefix(p, leasesPath) && s.leases == noLeaseAPI:
		http.NotFound(w, r)
		return
	case strings.HasPrefix(p, leasesPath) && s.leases == noLeaseNamespace:
		kubeclienttest.WriteStatus(w, http.StatusNotFound, "NotFound", "kube-node-lease")
		return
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
		if status && s.conflict {
			s.conflict = false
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
