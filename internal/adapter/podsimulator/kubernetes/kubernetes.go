// Package kubernetes は、port.PodSimulator を、kube-apiserver の Pod と、模擬する Node の Box のエージェントの
// サンドボックス（agent.SandboxAPI）で実装する（docs/decisions/0024-pod-sandbox-and-node-runtime.md の案A）。
// クラスタへの接続は internal/adapter/internal/kubeclient と共有する。
package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8stypes "k8s.io/apimachinery/pkg/types"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/kubeclient"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録名。
const Name = "kubernetes"

// Config は、クラスタへの接続の設定。
type Config = kubeclient.Config

var podsGVR = schema.GroupVersionResource{Version: "v1", Resource: "pods"}

// PodSimulatorConfig は PodSimulator の設定。
type PodSimulatorConfig struct {
	Config
	// NodeName は模擬する Node の名前。この Node に割り当てられた Pod だけを動かす。
	NodeName string
	// Sandboxes は、模擬する Node の Box のエージェントのサンドボックスの操作。
	Sandboxes agent.SandboxAPI
	// Now は、Pod の status に書く時刻を返す。nil なら time.Now。
	Now func() time.Time
	// HostIP は、Pod の status.hostIP と status.hostIPs に書く、模擬する Node の IP。空なら書かない。
	HostIP string
}

// PodSimulator は port.PodSimulator の実装。
//
// 1回の Sync で、模擬する Node に割り当てられた Pod を spec.nodeName で絞って一覧し、エージェントのサンドボックスの
// 一覧と比べる。いらなくなったサンドボックスを先に消し（IP を空けるため）、足りないサンドボックスを作り、status が
// まだそろっていない Pod にだけ podIP、Running の phase、True の Ready の condition を書く。
//
// 消している途中の（deletionTimestamp のある）Pod は、kubelet と同じく、サンドボックスを消してから猶予0で消す。
// kubelet がいないと、Node に割り当てられた Pod は Terminating のまま残るため。
//
// 1つの Pod でそろえられなくても、ほかの Pod は続け、エラーをまとめて返す。次の Sync で同じ状態に向けてやり直す。
type PodSimulator struct {
	conn      *kubeclient.Connection
	node      string
	sandboxes agent.SandboxAPI
	now       func() time.Time
	hostIP    string
}

var _ port.PodSimulator = (*PodSimulator)(nil)

// NewPodSimulator は PodSimulator を返す。作るだけではクラスタにもエージェントにも接続しない。
func NewPodSimulator(cfg PodSimulatorConfig) (*PodSimulator, error) {
	if cfg.NodeName == "" {
		return nil, errors.New("kubernetes: PodSimulatorConfig.NodeName is empty")
	}
	if cfg.Sandboxes == nil {
		return nil, errors.New("kubernetes: PodSimulatorConfig.Sandboxes is nil")
	}
	conn, err := kubeclient.NewConnection(cfg.Config)
	if err != nil {
		return nil, err
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	return &PodSimulator{conn: conn, node: cfg.NodeName, sandboxes: cfg.Sandboxes, now: now, hostIP: cfg.HostIP}, nil
}

// Sync は port.PodSimulator を満たす。
func (s *PodSimulator) Sync(ctx context.Context) error {
	cl, err := s.conn.Clients()
	if err != nil {
		return err
	}
	pods := cl.Dynamic.Resource(podsGVR)
	list, err := pods.List(ctx, metav1.ListOptions{FieldSelector: "spec.nodeName=" + s.node})
	if err != nil {
		return fmt.Errorf("kubernetes: list pods on node %s: %w", s.node, kubeclient.MapError(err))
	}
	var podList corev1.PodList
	if err := k8sruntime.DefaultUnstructuredConverter.FromUnstructured(list.UnstructuredContent(), &podList); err != nil {
		return fmt.Errorf("kubernetes: convert pods: %w", err)
	}
	existing, err := s.sandboxes.ListSandboxes(ctx)
	if err != nil {
		return fmt.Errorf("kubernetes: list sandboxes: %w", err)
	}
	p := plan(podList.Items, existing)

	var errs []error
	for _, uid := range p.remove {
		if err := s.sandboxes.DeleteSandbox(ctx, uid); err != nil {
			errs = append(errs, fmt.Errorf("kubernetes: delete sandbox %s: %w", uid, err))
		}
	}
	for _, pod := range p.finish {
		err := pods.Namespace(pod.Namespace).Delete(ctx, pod.Name, forceDelete(pod.UID))
		if err != nil && !isGone(err) {
			errs = append(errs, fmt.Errorf("kubernetes: delete pod %s/%s: %w", pod.Namespace, pod.Name, kubeclient.MapError(err)))
		}
	}
	now := s.now()
	for _, pod := range p.run {
		sb, err := s.sandboxes.CreateSandbox(ctx, sandboxSpec(pod))
		if err != nil {
			errs = append(errs, fmt.Errorf("kubernetes: create sandbox of pod %s/%s: %w", pod.Namespace, pod.Name, err))
			continue
		}
		if isRunningWith(pod, sb.IP, s.hostIP) {
			continue
		}
		patch, err := json.Marshal(map[string]any{"status": runningStatus(pod, sb.IP, s.hostIP, now)})
		if err != nil {
			return fmt.Errorf("kubernetes: encode status of pod %s/%s: %w", pod.Namespace, pod.Name, err)
		}
		if _, err := pods.Namespace(pod.Namespace).Patch(ctx, pod.Name, k8stypes.MergePatchType, patch, metav1.PatchOptions{}, "status"); err != nil && !isGone(err) {
			errs = append(errs, fmt.Errorf("kubernetes: write status of pod %s/%s: %w", pod.Namespace, pod.Name, kubeclient.MapError(err)))
		}
	}
	return errors.Join(errs...)
}

// syncPlan は、1回の Sync でする操作。
type syncPlan struct {
	// remove は、消すサンドボックスの UID。
	remove []string
	// finish は、サンドボックスを消したあとに猶予0で消す、消している途中の Pod。
	finish []corev1.Pod
	// run は、サンドボックスを作って（あれば使って）動かす Pod。
	run []corev1.Pod
}

// plan は、Node に割り当てられた Pod と、今あるサンドボックスから、1回の Sync でする操作を決める。
// 終わった（Succeeded か Failed の）Pod と消している途中の Pod は動かさず、そのサンドボックスを消す。
func plan(pods []corev1.Pod, existing []agent.Sandbox) syncPlan {
	var p syncPlan
	keep := map[string]bool{}
	for _, pod := range pods {
		switch {
		case pod.DeletionTimestamp != nil:
			p.finish = append(p.finish, pod)
		case pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed:
		default:
			keep[string(pod.UID)] = true
			p.run = append(p.run, pod)
		}
	}
	for _, sb := range existing {
		if !keep[sb.Spec.UID] {
			p.remove = append(p.remove, sb.Spec.UID)
		}
	}
	return p
}

// sandboxSpec は、Pod のサンドボックスの spec を返す。ポートは、すべてのコンテナの ports を並べたもの。
func sandboxSpec(pod corev1.Pod) agent.SandboxSpec {
	spec := agent.SandboxSpec{UID: string(pod.UID), Namespace: pod.Namespace, Name: pod.Name}
	for _, c := range pod.Spec.Containers {
		for _, port := range c.Ports {
			protocol := agent.Protocol(port.Protocol)
			if protocol == "" {
				protocol = agent.ProtocolTCP
			}
			spec.Ports = append(spec.Ports, agent.SandboxPort{Name: port.Name, Protocol: protocol, Port: port.ContainerPort})
		}
	}
	return spec
}

// readyConditions は、動いている Pod に kubelet が書く condition の種類。
var readyConditions = []corev1.PodConditionType{corev1.PodScheduled, corev1.PodInitialized, corev1.ContainersReady, corev1.PodReady}

// isRunningWith は、Pod の status が、hostIP の Node の上で ip で動いていて準備のできたものになっていれば true を返す。
func isRunningWith(pod corev1.Pod, ip netip.Addr, hostIP string) bool {
	if pod.Status.Phase != corev1.PodRunning || pod.Status.PodIP != ip.String() || pod.Status.HostIP != hostIP {
		return false
	}
	for _, want := range readyConditions {
		if !hasTrueCondition(pod, want) {
			return false
		}
	}
	return true
}

func hasTrueCondition(pod corev1.Pod, t corev1.PodConditionType) bool {
	for _, c := range pod.Status.Conditions {
		if c.Type == t {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}

// runningStatus は、hostIP の Node の上で ip で動いていて準備のできた Pod の status を返す。hostIP が空なら
// hostIP と hostIPs は書かない。merge patch で書くので、conditions と containerStatuses は丸ごと置き換わる。
func runningStatus(pod corev1.Pod, ip netip.Addr, hostIP string, now time.Time) corev1.PodStatus {
	t := metav1.NewTime(now)
	status := corev1.PodStatus{
		Phase:     corev1.PodRunning,
		PodIP:     ip.String(),
		PodIPs:    []corev1.PodIP{{IP: ip.String()}},
		StartTime: &t,
	}
	if hostIP != "" {
		status.HostIP = hostIP
		status.HostIPs = []corev1.HostIP{{IP: hostIP}}
	}
	for _, ct := range readyConditions {
		status.Conditions = append(status.Conditions, corev1.PodCondition{Type: ct, Status: corev1.ConditionTrue, LastTransitionTime: t})
	}
	for _, c := range pod.Spec.Containers {
		status.ContainerStatuses = append(status.ContainerStatuses, corev1.ContainerStatus{
			Name:    c.Name,
			Image:   c.Image,
			Ready:   true,
			Started: ptr(true),
			State:   corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: t}},
		})
	}
	return status
}

// forceDelete は、uid の Pod だけを猶予0で消すオプションを返す（同じ名前で作り直された Pod は消さない）。
func forceDelete(uid k8stypes.UID) metav1.DeleteOptions {
	return metav1.DeleteOptions{GracePeriodSeconds: ptr(int64(0)), Preconditions: &metav1.Preconditions{UID: &uid}}
}

// isGone は、Pod がもうないか、同じ名前の別の Pod に変わっていたエラーなら true を返す。
func isGone(err error) bool {
	return apierrors.IsNotFound(err) || apierrors.IsConflict(err)
}

func ptr[T any](v T) *T { return &v }
