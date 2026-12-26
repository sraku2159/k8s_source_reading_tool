// Package kubernetes は、port.NodeSimulator を kube-apiserver の Node と Lease を自前で更新して実装する。
// クラスタへの接続は internal/adapter/internal/kubeclient と共有する。
package kubernetes

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"sync"
	"time"

	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	k8sresource "k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/kubeclient"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録名。
const Name = "kubernetes"

// Config は、クラスタへの接続の設定。
type Config = kubeclient.Config

// DefaultNodeName は、模擬する Node のデフォルトの名前。
const DefaultNodeName = "kaidoku-node-0"

// nodeLeaseSeconds は、Node の Lease の期間（kubelet のデフォルトと同じ40秒）。更新は usecase.KeepNodes が10秒ごとに行う。
const nodeLeaseSeconds int32 = 40

var (
	nodesGVR  = schema.GroupVersionResource{Version: "v1", Resource: "nodes"}
	leasesGVR = schema.GroupVersionResource{Group: "coordination.k8s.io", Version: "v1", Resource: "leases"}
)

// NodeSimulatorConfig は NodeSimulator の設定。
type NodeSimulatorConfig struct {
	Config
	// NodeName は模擬する Node の名前。空なら DefaultNodeName。
	NodeName string
	// Now は、Lease の更新の時刻と、Node の condition の時刻を返す。nil なら time.Now。
	Now func() time.Time
	// InternalIP は、Node の status.addresses に書く InternalIP。空なら addresses を書かない。kube-proxy は
	// これを Node の IP とみなす（ないと 127.0.0.1 にする）。
	InternalIP string
	// PodCIDR は、Node の spec.podCIDR と spec.podCIDRs に書く範囲。空なら書かない。spec.podCIDR は一度書くと
	// 変えられないので、すでに書いてある Node では書き換えない。
	PodCIDR string
}

// NodeSimulator は port.NodeSimulator の実装（docs/experiments/0001-node-simulation.md の、Node と Lease を
// 自前で更新する案。試作は experiments/node-sim/selfsim）。
//
// Ready の condition と allocatable を持った Node を1回の POST で作り、kube-node-lease 名前空間に同じ名前の
// Lease を作って spec.renewTime を進める。node lifecycle controller が Node の condition を Unknown にしていたら
// （Lease が止まったあいだなど）、kubelet と同じく status で書き戻す。IP と Pod の IP の範囲が設定にあれば、
// kubelet と同じく status.addresses と spec.podCIDR も書く（docs/experiments/0005-breakpoint-lease.md の
// 「案と別に要る対策」）。Pod には書き込まない。
//
// クラスタが Lease で生存を確かめないとき（Lease の API か kube-node-lease 名前空間がないとき）は、Lease の代わりに、
// Ready の lastHeartbeatTime を毎回進める。どちらの方法で伝えるかは、クラスタの答えで毎回決める
// （docs/decisions/0035-version-differences.md の「Node の生存の伝え方」）。
//
// Lease は、kubelet と同じく手元に持ったものを PUT で更新し、競合したときと消えていたときだけ読み直す
// （模擬の処理のリクエストを、Lease の PUT と Node の GET の2つに抑える）。
type NodeSimulator struct {
	conn *kubeclient.Connection
	node nodeFacts
	now  func() time.Time

	mu    sync.Mutex
	lease *unstructured.Unstructured
}

var _ port.NodeSimulator = (*NodeSimulator)(nil)

// NewNodeSimulator は NodeSimulator を返す。作るだけではクラスタに接続しない。
func NewNodeSimulator(cfg NodeSimulatorConfig) (*NodeSimulator, error) {
	conn, err := kubeclient.NewConnection(cfg.Config)
	if err != nil {
		return nil, err
	}
	name := cfg.NodeName
	if name == "" {
		name = DefaultNodeName
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	return &NodeSimulator{conn: conn, node: nodeFacts{name: name, internalIP: cfg.InternalIP, podCIDR: cfg.PodCIDR}, now: now}, nil
}

// nodeFacts は、模擬する Node に書く名前、IP、Pod の IP の範囲。
type nodeFacts struct {
	name       string
	internalIP string
	podCIDR    string
}

// Sync は port.NodeSimulator を満たす。
func (s *NodeSimulator) Sync(ctx context.Context) error {
	cl, err := s.conn.Clients()
	if err != nil {
		return err
	}
	now := s.now()
	leased, err := s.syncLease(ctx, cl, now)
	if err != nil {
		return err
	}
	err = s.syncNode(ctx, cl, now, !leased)
	if apierrors.IsConflict(err) {
		// 読んでから書くまでのあいだに、kube-controller-manager などが Node を書き換えた。読み直して1回だけやり直す。
		err = s.syncNode(ctx, cl, now, !leased)
	}
	return err
}

// syncNode は、Node がなければ作り、割り当てられない状態になっていれば status で書き戻す。heartbeat なら、Ready の
// lastHeartbeatTime も now にする。
func (s *NodeSimulator) syncNode(ctx context.Context, cl *kubeclient.Clients, now time.Time, heartbeat bool) error {
	nodes := cl.Dynamic.Resource(nodesGVR)
	got, err := nodes.Get(ctx, s.node.name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		u, err := toUnstructuredObject(simulatedNode(s.node, now))
		if err != nil {
			return err
		}
		if _, err := nodes.Create(ctx, u, metav1.CreateOptions{}); err != nil && !apierrors.IsAlreadyExists(err) {
			return fmt.Errorf("kubernetes: create node %s: %w", s.node.name, kubeclient.MapError(err))
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("kubernetes: get node %s: %w", s.node.name, kubeclient.MapError(err))
	}
	var node corev1.Node
	if err := k8sruntime.DefaultUnstructuredConverter.FromUnstructured(got.Object, &node); err != nil {
		return fmt.Errorf("kubernetes: read node %s: %w", s.node.name, err)
	}
	if withCIDR, changed := withPodCIDR(node, s.node.podCIDR); changed {
		u, err := toUnstructuredObject(&withCIDR)
		if err != nil {
			return err
		}
		updated, err := nodes.Update(ctx, u, metav1.UpdateOptions{})
		if err != nil {
			return fmt.Errorf("kubernetes: set pod cidr of node %s: %w", s.node.name, kubeclient.MapError(err))
		}
		if err := k8sruntime.DefaultUnstructuredConverter.FromUnstructured(updated.Object, &node); err != nil {
			return fmt.Errorf("kubernetes: read node %s: %w", s.node.name, err)
		}
	}
	healthy, conditionsChanged := withHealthyConditions(node, now, heartbeat)
	restored, addrChanged := withAddresses(healthy, s.node.addresses())
	if !conditionsChanged && !addrChanged {
		return nil
	}
	u, err := toUnstructuredObject(&restored)
	if err != nil {
		return err
	}
	if _, err := nodes.UpdateStatus(ctx, u, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("kubernetes: update status of node %s: %w", s.node.name, kubeclient.MapError(err))
	}
	return nil
}

// syncLease は、手元の Lease の renewTime を now にして PUT する。手元になければ読み、消えていれば作る。
// 競合したら読み直して1回だけやり直す。クラスタに Lease を置けなければ（作るときに 404 が返る。Lease の API が
// ないか、kube-node-lease 名前空間がない）、エラーにせず false を返す。この名前空間は、Lease で生存を確かめる
// バージョンの kube-apiserver が、起動してすぐ自分で作る。
func (s *NodeSimulator) syncLease(ctx context.Context, cl *kubeclient.Clients, now time.Time) (bool, error) {
	leases := cl.Dynamic.Resource(leasesGVR).Namespace(corev1.NamespaceNodeLease)
	s.mu.Lock()
	defer s.mu.Unlock()
	for attempt := 0; ; attempt++ {
		if s.lease == nil {
			got, err := leases.Get(ctx, s.node.name, metav1.GetOptions{})
			switch {
			case apierrors.IsNotFound(err):
				u, err := toUnstructuredObject(simulatedLease(s.node.name, now))
				if err != nil {
					return false, err
				}
				created, err := leases.Create(ctx, u, metav1.CreateOptions{})
				if apierrors.IsNotFound(err) {
					return false, nil
				}
				if err != nil {
					return false, fmt.Errorf("kubernetes: create lease %s: %w", s.node.name, kubeclient.MapError(err))
				}
				s.lease = created
				return true, nil
			case err != nil:
				return false, fmt.Errorf("kubernetes: get lease %s: %w", s.node.name, kubeclient.MapError(err))
			}
			s.lease = got
		}
		next, err := renewed(s.lease, now)
		if err != nil {
			return false, err
		}
		updated, err := leases.Update(ctx, next, metav1.UpdateOptions{})
		if err == nil {
			s.lease = updated
			return true, nil
		}
		// 競合（ほかが書いた）か、消えていた（データを初期化した）なら、読み直してやり直す。
		s.lease = nil
		if attempt > 0 || !(apierrors.IsConflict(err) || apierrors.IsNotFound(err)) {
			return false, fmt.Errorf("kubernetes: renew lease %s: %w", s.node.name, kubeclient.MapError(err))
		}
	}
}

// simulatedNode は、Ready の condition と allocatable を持った Node を返す（selfsim と同じ形）。node に IP と
// Pod の IP の範囲があれば、status.addresses と spec.podCIDR にも書く。
func simulatedNode(node nodeFacts, now time.Time) *corev1.Node {
	name := node.name
	res := corev1.ResourceList{
		corev1.ResourceCPU:    k8sresource.MustParse("4"),
		corev1.ResourceMemory: k8sresource.MustParse("8Gi"),
		corev1.ResourcePods:   k8sresource.MustParse("110"),
	}
	return &corev1.Node{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Node"},
		ObjectMeta: metav1.ObjectMeta{
			Name: name,
			Labels: map[string]string{
				"kubernetes.io/hostname": name,
				"kubernetes.io/os":       "linux",
				"kubernetes.io/arch":     runtime.GOARCH,
			},
		},
		Spec: corev1.NodeSpec{PodCIDR: node.podCIDR, PodCIDRs: podCIDRs(node.podCIDR)},
		Status: corev1.NodeStatus{
			Capacity:    res,
			Allocatable: res,
			Conditions:  []corev1.NodeCondition{readyCondition(now)},
			Addresses:   node.addresses(),
		},
	}
}

// addresses は、Node の status.addresses に書く InternalIP と Hostname を返す。IP がなければ nil（書かない）。
func (n nodeFacts) addresses() []corev1.NodeAddress {
	if n.internalIP == "" {
		return nil
	}
	return []corev1.NodeAddress{
		{Type: corev1.NodeInternalIP, Address: n.internalIP},
		{Type: corev1.NodeHostName, Address: n.name},
	}
}

func podCIDRs(cidr string) []string {
	if cidr == "" {
		return nil
	}
	return []string{cidr}
}

// withPodCIDR は、node の spec.podCIDR がまだなく cidr があれば、cidr を書いたものと true を返す。spec.podCIDR は
// 一度書くと変えられないので、すでにあるときは node をそのまま返す。
func withPodCIDR(node corev1.Node, cidr string) (corev1.Node, bool) {
	if cidr == "" || node.Spec.PodCIDR != "" {
		return node, false
	}
	out := *node.DeepCopy()
	out.Spec.PodCIDR = cidr
	out.Spec.PodCIDRs = podCIDRs(cidr)
	return out, true
}

// withAddresses は、addrs があって node の status.addresses と違えば、addrs にしたものと true を返す。
func withAddresses(node corev1.Node, addrs []corev1.NodeAddress) (corev1.Node, bool) {
	if len(addrs) == 0 || slices.Equal(node.Status.Addresses, addrs) {
		return node, false
	}
	out := *node.DeepCopy()
	out.Status.Addresses = addrs
	return out, true
}

func readyCondition(now time.Time) corev1.NodeCondition {
	return simulatedCondition(corev1.NodeReady, corev1.ConditionTrue, "KubeletReady", now)
}

func simulatedCondition(kind corev1.NodeConditionType, status corev1.ConditionStatus, reason string, now time.Time) corev1.NodeCondition {
	t := metav1.NewTime(now)
	return corev1.NodeCondition{
		Type:               kind,
		Status:             status,
		Reason:             reason,
		Message:            "simulated by kaidoku-dev",
		LastHeartbeatTime:  t,
		LastTransitionTime: t,
	}
}

// withHealthyConditions は、node の condition を kubelet が送る正常な値にしたものと、変えたかを返す。
//   - Ready が True でなければ True にする。
//   - ほかの condition が Unknown なら False（問題なし）にする。node lifecycle controller は、生存を確かめられなくなった
//     Node の、Ready のほかの condition（OutOfDisk、MemoryPressure など。バージョンで違う）も Unknown にする。v1.6 の
//     kube-scheduler は、OutOfDisk が False でない Node に Pod を割り当てない
//     （https://github.com/kubernetes/kubernetes/blob/v1.6.13/plugin/pkg/scheduler/factory/factory.go#L482）。
//   - heartbeat なら、True のままの Ready の lastHeartbeatTime を now にする。
//
// 変えるものがなければ node をそのまま返す。
func withHealthyConditions(node corev1.Node, now time.Time, heartbeat bool) (corev1.Node, bool) {
	out := *node.DeepCopy()
	found, changed := false, false
	for i := range out.Status.Conditions {
		switch c := &out.Status.Conditions[i]; {
		case c.Type == corev1.NodeReady && c.Status != corev1.ConditionTrue:
			*c = readyCondition(now)
			found, changed = true, true
		case c.Type == corev1.NodeReady:
			found = true
			if heartbeat {
				c.LastHeartbeatTime = metav1.NewTime(now)
				changed = true
			}
		case c.Status == corev1.ConditionUnknown:
			*c = simulatedCondition(c.Type, corev1.ConditionFalse, "NoProblem", now)
			changed = true
		}
	}
	if !found {
		out.Status.Conditions = append(out.Status.Conditions, readyCondition(now))
		changed = true
	}
	if !changed {
		return node, false
	}
	return out, true
}

func simulatedLease(name string, now time.Time) *coordinationv1.Lease {
	seconds := nodeLeaseSeconds
	renew := metav1.NewMicroTime(now)
	return &coordinationv1.Lease{
		TypeMeta:   metav1.TypeMeta{APIVersion: "coordination.k8s.io/v1", Kind: "Lease"},
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: corev1.NamespaceNodeLease},
		Spec: coordinationv1.LeaseSpec{
			HolderIdentity:       &name,
			LeaseDurationSeconds: &seconds,
			RenewTime:            &renew,
		},
	}
}

// renewed は、lease の spec.renewTime を now にした複製を返す。
func renewed(lease *unstructured.Unstructured, now time.Time) (*unstructured.Unstructured, error) {
	next := lease.DeepCopy()
	renew, err := metav1.NewMicroTime(now).MarshalJSON()
	if err != nil {
		return nil, err
	}
	// MarshalJSON は引用符つきの文字列を返す。
	if err := unstructured.SetNestedField(next.Object, string(renew[1:len(renew)-1]), "spec", "renewTime"); err != nil {
		return nil, fmt.Errorf("kubernetes: set renewTime of lease %s: %w", lease.GetName(), err)
	}
	return next, nil
}

func toUnstructuredObject(obj any) (*unstructured.Unstructured, error) {
	m, err := k8sruntime.DefaultUnstructuredConverter.ToUnstructured(obj)
	if err != nil {
		return nil, fmt.Errorf("kubernetes: convert %T: %w", obj, err)
	}
	return &unstructured.Unstructured{Object: m}, nil
}
