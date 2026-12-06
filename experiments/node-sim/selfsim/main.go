// selfsim は「Node と Lease を自前で更新する案」の試作である。
//
// Ready の condition と allocatable を持った Node を1回の POST で作り、
// kube-node-lease 名前空間に同じ名前の Lease を作って、決まった間隔で
// spec.renewTime を進める。kaidoku-dev に組み込むときの分量とメモリを
// 見積もるために、client-go で書いている。
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

func main() {
	kubeconfig := flag.String("kubeconfig", os.Getenv("KUBECONFIG"), "kubeconfig のパス")
	nodeName := flag.String("node-name", "sim-node-0", "作る Node の名前")
	leaseSeconds := flag.Int("lease-duration-seconds", 40, "Lease の期間（kubelet のデフォルトと同じ40秒）")
	interval := flag.Duration("renew-interval", 10*time.Second, "Lease を更新する間隔（kubelet と同じく期間の4分の1）")
	flag.Parse()

	cfg, err := clientcmd.BuildConfigFromFlags("", *kubeconfig)
	if err != nil {
		log.Fatalf("kubeconfig: %v", err)
	}
	cfg.UserAgent = "kaidoku-node-sim"
	cs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		log.Fatalf("client: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := createNode(ctx, cs, *nodeName); err != nil {
		log.Fatalf("create node: %v", err)
	}
	lease, err := createLease(ctx, cs, *nodeName, int32(*leaseSeconds))
	if err != nil {
		log.Fatalf("create lease: %v", err)
	}
	log.Printf("node %s and lease created; renewing every %s", *nodeName, *interval)

	ticker := time.NewTicker(*interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			lease, err = renewLease(ctx, cs, lease)
			if err != nil {
				// 更新が止まると、猶予の50秒のあとに unreachable の taint が付き、
				// 新しい Pod が割り当てられなくなる。気づけるようにログに出す。
				log.Printf("renew lease failed: %v", err)
			}
		}
	}
}

func createNode(ctx context.Context, cs kubernetes.Interface, name string) error {
	now := metav1.Now()
	res := corev1.ResourceList{
		corev1.ResourceCPU:    resource.MustParse("4"),
		corev1.ResourceMemory: resource.MustParse("8Gi"),
		corev1.ResourcePods:   resource.MustParse("110"),
	}
	node := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name: name,
			Labels: map[string]string{
				"kubernetes.io/hostname": name,
				"kubernetes.io/os":       "linux",
				"kubernetes.io/arch":     runtime.GOARCH,
			},
		},
		Status: corev1.NodeStatus{
			Capacity:    res,
			Allocatable: res,
			Conditions: []corev1.NodeCondition{{
				Type:               corev1.NodeReady,
				Status:             corev1.ConditionTrue,
				Reason:             "KubeletReady",
				Message:            "simulated by kaidoku-dev",
				LastHeartbeatTime:  now,
				LastTransitionTime: now,
			}},
		},
	}
	_, err := cs.CoreV1().Nodes().Create(ctx, node, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		return nil
	}
	return err
}

func createLease(ctx context.Context, cs kubernetes.Interface, name string, seconds int32) (*coordinationv1.Lease, error) {
	now := metav1.NowMicro()
	lease := &coordinationv1.Lease{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: corev1.NamespaceNodeLease},
		Spec: coordinationv1.LeaseSpec{
			HolderIdentity:       &name,
			LeaseDurationSeconds: &seconds,
			RenewTime:            &now,
		},
	}
	created, err := cs.CoordinationV1().Leases(corev1.NamespaceNodeLease).Create(ctx, lease, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		return cs.CoordinationV1().Leases(corev1.NamespaceNodeLease).Get(ctx, name, metav1.GetOptions{})
	}
	return created, err
}

// renewLease は kubelet と同じく、手元の Lease を Update で書き換える。
// 競合したときだけ GET し直す。
func renewLease(ctx context.Context, cs kubernetes.Interface, lease *coordinationv1.Lease) (*coordinationv1.Lease, error) {
	leases := cs.CoordinationV1().Leases(lease.Namespace)
	next := lease.DeepCopy()
	now := metav1.NowMicro()
	next.Spec.RenewTime = &now
	updated, err := leases.Update(ctx, next, metav1.UpdateOptions{})
	if apierrors.IsConflict(err) {
		latest, gerr := leases.Get(ctx, lease.Name, metav1.GetOptions{})
		if gerr != nil {
			return lease, gerr
		}
		return renewLease(ctx, cs, latest)
	}
	if err != nil {
		return lease, err
	}
	return updated, nil
}
