package kubernetes_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agenttest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/kubeclient/kubeclienttest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/podsimulator/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
)

const (
	nodeName  = "kaidoku-node-0"
	otherNode = "other-node"
	namespace = "default"
)

func TestContractPodSimulator(t *testing.T) {
	contract.RunPodSimulator(t, func(t *testing.T) contract.PodSimulatorFixture {
		srv := newPodAPIServer(t)
		sandboxes := agenttest.NewSandboxes()
		sim := newSimulator(t, srv, sandboxes)
		return contract.PodSimulatorFixture{
			Simulator: sim,
			AddPod: func(_ context.Context, name string, placement contract.Placement) {
				node := map[contract.Placement]string{contract.OnNode: nodeName, contract.OnOtherNode: otherNode}[placement]
				srv.add(podObject(name, node, nil))
			},
			DeletePod: func(_ context.Context, name string) { srv.remove(name) },
			Observe: func(_ context.Context, name string) (contract.PodObservation, bool) {
				pod, ok := srv.get(name)
				if !ok {
					return contract.PodObservation{}, false
				}
				return observe(pod), true
			},
			HasSandbox: func(ctx context.Context, name string) bool { return hasSandbox(t, ctx, sandboxes, name) },
		}
	})
}

// 消している途中の Pod は、サンドボックスを消してから猶予0で消す（kubelet がいないと Terminating のまま残るため）。
func TestSyncFinishesTerminatingPod(t *testing.T) {
	ctx := context.Background()
	srv := newPodAPIServer(t)
	sandboxes := agenttest.NewSandboxes()
	sim := newSimulator(t, srv, sandboxes)
	srv.add(podObject("a", nodeName, nil))
	if err := sim.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	uid := srv.uid("a")
	srv.markDeleting("a")
	if err := sim.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if hasSandbox(t, ctx, sandboxes, "a") {
		t.Error("sandbox of the terminating pod remains")
	}
	if _, ok := srv.get("a"); ok {
		t.Error("terminating pod remains")
	}
	if got := srv.deleteRequests(); len(got) != 1 || got[0] != uid+" grace=0" {
		t.Errorf("delete requests = %v, want one with uid %s and grace 0", got, uid)
	}
}

// 2回目の Sync は、status のそろった Pod に書き込まない。
func TestSyncWritesStatusOnlyWhenItChanges(t *testing.T) {
	ctx := context.Background()
	srv := newPodAPIServer(t)
	sim := newSimulator(t, srv, agenttest.NewSandboxes())
	srv.add(podObject("a", nodeName, nil))
	if err := sim.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	first := srv.statusWrites()
	if err := sim.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if first != 1 || srv.statusWrites() != 1 {
		t.Errorf("status writes = %d after the first Sync and %d after the second, want 1 and 1", first, srv.statusWrites())
	}
}

// Node の IP があれば status.hostIP と status.hostIPs に書く。Node の IP が変われば書き直す。
func TestSyncWritesHostIP(t *testing.T) {
	ctx := context.Background()
	srv := newPodAPIServer(t)
	sandboxes := agenttest.NewSandboxes()
	srv.add(podObject("a", nodeName, nil))
	if err := newSimulatorOn(t, srv, sandboxes, "192.168.107.5").Sync(ctx); err != nil {
		t.Fatal(err)
	}
	checkHostIP(t, srv, "a", "192.168.107.5")
	if err := newSimulatorOn(t, srv, sandboxes, "192.168.107.6").Sync(ctx); err != nil {
		t.Fatal(err)
	}
	checkHostIP(t, srv, "a", "192.168.107.6")
	if got := srv.statusWrites(); got != 2 {
		t.Errorf("status writes = %d, want 2", got)
	}
}

func checkHostIP(t *testing.T, srv *podAPIServer, name, want string) {
	t.Helper()
	pod, _ := srv.get(name)
	status, _ := pod["status"].(map[string]any)
	hostIPs, _ := status["hostIPs"].([]any)
	if status["hostIP"] != want || len(hostIPs) != 1 || hostIPs[0].(map[string]any)["ip"] != want {
		t.Errorf("pod %s: hostIP = %v, hostIPs = %v, want %s", name, status["hostIP"], hostIPs, want)
	}
}

// サンドボックスのポートは、すべてのコンテナの ports（protocol がなければ TCP）。
func TestSyncGivesContainerPortsToSandbox(t *testing.T) {
	ctx := context.Background()
	srv := newPodAPIServer(t)
	sandboxes := agenttest.NewSandboxes()
	sim := newSimulator(t, srv, sandboxes)
	srv.add(podObject("a", nodeName, []any{
		map[string]any{"name": "web", "image": "nginx", "ports": []any{map[string]any{"name": "http", "containerPort": int64(8080)}}},
		map[string]any{"name": "dns", "image": "coredns", "ports": []any{map[string]any{"containerPort": int64(53), "protocol": "UDP"}}},
	}))
	if err := sim.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	list, err := sandboxes.ListSandboxes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []agent.SandboxPort{{Name: "http", Protocol: agent.ProtocolTCP, Port: 8080}, {Protocol: agent.ProtocolUDP, Port: 53}}
	if len(list) != 1 || len(list[0].Spec.Ports) != 2 || list[0].Spec.Ports[0] != want[0] || list[0].Spec.Ports[1] != want[1] {
		t.Errorf("sandboxes = %+v, want one with ports %+v", list, want)
	}
}

// サンドボックスを作れなかった Pod があっても、ほかの Pod は動かし、エラーを返す。
func TestSyncContinuesPastFailingPod(t *testing.T) {
	ctx := context.Background()
	srv := newPodAPIServer(t)
	sandboxes := &failingSandboxes{Sandboxes: agenttest.NewSandboxes(), fail: "bad"}
	sim := newSimulator(t, srv, sandboxes)
	srv.add(podObject("bad", nodeName, nil))
	srv.add(podObject("good", nodeName, nil))
	if err := sim.Sync(ctx); err == nil {
		t.Error("Sync = nil, want the error of the failing pod")
	}
	if got, _ := srv.get("good"); !observe(got).Running {
		t.Error("the other pod is not running")
	}
}

func TestNewPodSimulatorNeedsNodeAndSandboxes(t *testing.T) {
	cfg := kubernetes.PodSimulatorConfig{Config: kubernetes.Config{Kubeconfig: "x"}}
	if _, err := kubernetes.NewPodSimulator(cfg); err == nil {
		t.Error("no node name: err = nil")
	}
	cfg.NodeName = nodeName
	if _, err := kubernetes.NewPodSimulator(cfg); err == nil {
		t.Error("no sandboxes: err = nil")
	}
}

func newSimulator(t *testing.T, srv *podAPIServer, sandboxes agent.SandboxAPI) *kubernetes.PodSimulator {
	t.Helper()
	return newSimulatorOn(t, srv, sandboxes, "")
}

// newSimulatorOn は、IP が hostIP の Node の Pod を動かす PodSimulator を返す。
func newSimulatorOn(t *testing.T, srv *podAPIServer, sandboxes agent.SandboxAPI, hostIP string) *kubernetes.PodSimulator {
	t.Helper()
	path := t.TempDir() + "/admin.kubeconfig"
	kubeclienttest.WriteKubeconfig(t, path, srv.URL)
	sim, err := kubernetes.NewPodSimulator(kubernetes.PodSimulatorConfig{
		Config:    kubernetes.Config{Kubeconfig: path},
		NodeName:  nodeName,
		Sandboxes: sandboxes,
		Now:       func() time.Time { return time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC) },
		HostIP:    hostIP,
	})
	if err != nil {
		t.Fatal(err)
	}
	return sim
}

func hasSandbox(t *testing.T, ctx context.Context, sandboxes agent.SandboxAPI, name string) bool {
	t.Helper()
	list, err := sandboxes.ListSandboxes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, sb := range list {
		if sb.Spec.Namespace == namespace && sb.Spec.Name == name {
			return true
		}
	}
	return false
}

type failingSandboxes struct {
	*agenttest.Sandboxes
	fail string
}

func (f *failingSandboxes) CreateSandbox(ctx context.Context, spec agent.SandboxSpec) (agent.Sandbox, error) {
	if spec.Name == f.fail {
		return agent.Sandbox{}, errors.New("cannot create")
	}
	return f.Sandboxes.CreateSandbox(ctx, spec)
}

func podObject(name, node string, containers []any) map[string]any {
	if containers == nil {
		containers = []any{map[string]any{"name": "main", "image": "busybox"}}
	}
	spec := map[string]any{"containers": containers}
	if node != "" {
		spec["nodeName"] = node
	}
	return map[string]any{
		"apiVersion": "v1",
		"kind":       "Pod",
		"metadata":   map[string]any{"name": name, "namespace": namespace},
		"spec":       spec,
	}
}

func observe(pod map[string]any) contract.PodObservation {
	status, _ := pod["status"].(map[string]any)
	var obs contract.PodObservation
	obs.IP, _ = status["podIP"].(string)
	obs.Running = status["phase"] == "Running"
	conds, _ := status["conditions"].([]any)
	for _, c := range conds {
		if m, _ := c.(map[string]any); m["type"] == "Ready" {
			obs.Ready = m["status"] == "True"
		}
	}
	return obs
}

// podAPIServer は、Pod の一覧（spec.nodeName の field selector だけ）、status の merge patch、削除だけに答える、
// テストのための小さな kube-apiserver。Pod は default の名前空間に置く。
type podAPIServer struct {
	*httptest.Server

	mu       sync.Mutex
	pods     map[string]map[string]any
	nextUID  int
	rv       int
	statuses int
	deletes  []string
}

func newPodAPIServer(t *testing.T) *podAPIServer {
	t.Helper()
	s := &podAPIServer{pods: map[string]map[string]any{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

func (s *podAPIServer) add(pod map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextUID++
	s.rv++
	meta := pod["metadata"].(map[string]any)
	meta["uid"] = "uid-" + strconv.Itoa(s.nextUID)
	meta["resourceVersion"] = strconv.Itoa(s.rv)
	s.pods[meta["name"].(string)] = pod
}

func (s *podAPIServer) remove(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pods, name)
}

func (s *podAPIServer) get(name string) (map[string]any, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pod, ok := s.pods[name]
	return pod, ok
}

func (s *podAPIServer) uid(name string) string {
	pod, _ := s.get(name)
	return pod["metadata"].(map[string]any)["uid"].(string)
}

// markDeleting は、Pod に deletionTimestamp を付ける（猶予のある削除を受けた kube-apiserver の模擬）。
func (s *podAPIServer) markDeleting(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pods[name]["metadata"].(map[string]any)["deletionTimestamp"] = "2026-12-14T00:00:00Z"
}

func (s *podAPIServer) statusWrites() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statuses
}

func (s *podAPIServer) deleteRequests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.deletes...)
}

const podsPath = "/api/v1/namespaces/" + namespace + "/pods/"

func (s *podAPIServer) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Method == http.MethodGet && r.URL.Path == "/api/v1/pods" {
		node, ok := strings.CutPrefix(r.URL.Query().Get("fieldSelector"), "spec.nodeName=")
		if !ok {
			kubeclienttest.WriteStatus(w, http.StatusBadRequest, "BadRequest", "want a spec.nodeName field selector")
			return
		}
		items := []any{}
		for _, pod := range s.pods {
			if spec := pod["spec"].(map[string]any); spec["nodeName"] == node {
				items = append(items, pod)
			}
		}
		kubeclienttest.WriteJSON(w, http.StatusOK, map[string]any{"apiVersion": "v1", "kind": "PodList", "metadata": map[string]any{}, "items": items})
		return
	}
	name, ok := strings.CutPrefix(r.URL.Path, podsPath)
	if !ok {
		kubeclienttest.WriteStatus(w, http.StatusNotFound, "NotFound", r.URL.Path)
		return
	}
	name, status := strings.CutSuffix(name, "/status")
	pod, exists := s.pods[name]
	if !exists {
		kubeclienttest.WriteStatus(w, http.StatusNotFound, "NotFound", name)
		return
	}
	switch {
	case r.Method == http.MethodPatch && status:
		var patch map[string]any
		if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
			kubeclienttest.WriteStatus(w, http.StatusBadRequest, "BadRequest", err.Error())
			return
		}
		pod["status"] = patch["status"]
		s.statuses++
		kubeclienttest.WriteJSON(w, http.StatusOK, pod)
	case r.Method == http.MethodDelete && !status:
		var opts struct {
			GracePeriodSeconds *int64 `json:"gracePeriodSeconds"`
			Preconditions      struct {
				UID string `json:"uid"`
			} `json:"preconditions"`
		}
		_ = json.NewDecoder(r.Body).Decode(&opts)
		grace := "default"
		if opts.GracePeriodSeconds != nil {
			grace = strconv.FormatInt(*opts.GracePeriodSeconds, 10)
		}
		s.deletes = append(s.deletes, opts.Preconditions.UID+" grace="+grace)
		if uid := pod["metadata"].(map[string]any)["uid"]; opts.Preconditions.UID != "" && opts.Preconditions.UID != uid {
			kubeclienttest.WriteStatus(w, http.StatusConflict, "Conflict", "uid precondition failed")
			return
		}
		delete(s.pods, name)
		kubeclienttest.WriteJSON(w, http.StatusOK, pod)
	default:
		kubeclienttest.WriteStatus(w, http.StatusMethodNotAllowed, "MethodNotAllowed", r.Method)
	}
}
