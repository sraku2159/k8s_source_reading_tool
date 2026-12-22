// Package kubernetes は、port.LeaseRemover を kube-apiserver への DELETE で実装する。消すのは、Lease
// （coordination.k8s.io/v1）と、leader election の annotation が付いた Endpoints と ConfigMap。
//
// どのオブジェクトがロックに使われるかを、バージョンの番号や --help のデフォルトでは決めず、クラスタに実際にあるかで決める。
// 設定で --leader-elect-resource-lock を変えた場合も、別のバージョンで動かしたときのロックがデータに残っている場合も、
// 同じ処理で消せるため（docs/decisions/0036-dynamic-capabilities.md、#802）。
//
// クラスタへの接続は internal/adapter/internal/kubeclient と共有する。
package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/rest"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/kubeclient"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録名。
const Name = "kubernetes"

// Config は、クラスタへの接続の設定。
type Config = kubeclient.Config

var leasesGVR = schema.GroupVersionResource{Group: "coordination.k8s.io", Version: "v1", Resource: "leases"}

// leaderAnnotation は、Endpoints と ConfigMap をロックに使うときに、client-go がリーダーを書く annotation
// （client-go v0.16 の tools/leaderelection/resourcelock/interface.go の LeaderElectionRecordAnnotationKey）。
const leaderAnnotation = "control-plane.alpha.kubernetes.io/leader"

// annotatedLocks は、annotation でロックに使われるリソース。ConfigMap は --leader-elect-resource-lock=configmaps のとき。
var annotatedLocks = []schema.GroupVersionResource{
	{Version: "v1", Resource: "endpoints"},
	{Version: "v1", Resource: "configmaps"},
}

// LeaseRemover は port.LeaseRemover の実装。leader election のロックを DELETE で消す。
type LeaseRemover struct {
	conn *kubeclient.Connection
}

var _ port.LeaseRemover = (*LeaseRemover)(nil)

// NewLeaseRemover は LeaseRemover を返す。作るだけではクラスタに接続しない。
func NewLeaseRemover(cfg Config) (*LeaseRemover, error) {
	conn, err := kubeclient.NewConnection(cfg)
	if err != nil {
		return nil, err
	}
	return &LeaseRemover{conn: conn}, nil
}

// RemoveLease は port.LeaseRemover を満たす。なかったロック（404）は消せたものとして扱う。Lease の API がない
// 古い kube-apiserver も 404 を返すので、同じ扱いになる。
func (r *LeaseRemover) RemoveLease(ctx context.Context, ref domain.LeaseRef) error {
	if err := validLeaseRef(ref); err != nil {
		return err
	}
	cl, err := r.conn.Clients()
	if err != nil {
		return err
	}
	errs := []error{deleteLock(ctx, cl, leasesGVR, ref, metav1.DeleteOptions{})}
	for _, gvr := range annotatedLocks {
		errs = append(errs, removeAnnotatedLock(ctx, cl, gvr, ref))
	}
	return errors.Join(errs...)
}

// removeAnnotatedLock は、ref の gvr のオブジェクトに leader election の annotation があれば消す。なければ、ほかの用途の
// オブジェクト（例: 監視のための Service の Endpoints）なので残す。
func removeAnnotatedLock(ctx context.Context, cl *kubeclient.Clients, gvr schema.GroupVersionResource, ref domain.LeaseRef) error {
	obj, err := lockMetadata(ctx, cl, gvr, ref)
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("kubernetes: get %s %s/%s: %w", gvr.Resource, ref.Namespace, ref.Name, err)
	}
	if _, locked := obj.Annotations[leaderAnnotation]; !locked {
		return nil
	}
	// annotation を確かめたオブジェクトだけを消す（そのあいだに同じ名前で作り直されたものは消さない）。
	return deleteLock(ctx, cl, gvr, ref, metav1.DeleteOptions{Preconditions: metav1.NewUIDPreconditions(string(obj.UID))})
}

// lockMetadata は、ref の gvr のオブジェクトの metadata を読む。v1.33 以降の kube-apiserver は Endpoints を読むたびに
// 非推奨の警告を返し、client-go はそれをログに出す。古いロックが残っていないかを見るだけなので、警告は捨てる。
func lockMetadata(ctx context.Context, cl *kubeclient.Clients, gvr schema.GroupVersionResource, ref domain.LeaseRef) (metav1.ObjectMeta, error) {
	raw, err := cl.Discovery.RESTClient().Get().
		AbsPath("api", gvr.Version, "namespaces", ref.Namespace, gvr.Resource, ref.Name).
		WarningHandler(rest.NoWarnings{}).
		Do(ctx).Raw()
	if err != nil {
		return metav1.ObjectMeta{}, err
	}
	var obj metav1.PartialObjectMetadata
	if err := json.Unmarshal(raw, &obj); err != nil {
		return metav1.ObjectMeta{}, err
	}
	return obj.ObjectMeta, nil
}

// deleteLock は ref の gvr のオブジェクトを消す。なければ何もしない。
func deleteLock(ctx context.Context, cl *kubeclient.Clients, gvr schema.GroupVersionResource, ref domain.LeaseRef, opts metav1.DeleteOptions) error {
	err := cl.Dynamic.Resource(gvr).Namespace(ref.Namespace).Delete(ctx, ref.Name, opts)
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("kubernetes: delete %s %s/%s: %w", gvr.Resource, ref.Namespace, ref.Name, err)
	}
	return nil
}

// validLeaseRef は ref が Kubernetes の名前の決まりに合うかを確かめる。
// 名前に "/" や ".." を含む値で、URL の別の場所を指さないようにする。
func validLeaseRef(ref domain.LeaseRef) error {
	if err := ref.Validate(); err != nil {
		return err
	}
	if msgs := validation.IsDNS1123Label(ref.Namespace); len(msgs) > 0 {
		return fmt.Errorf("kubernetes: lease namespace %q: %v: %w", ref.Namespace, msgs, domain.ErrInvalidArgument)
	}
	if msgs := validation.IsDNS1123Subdomain(ref.Name); len(msgs) > 0 {
		return fmt.Errorf("kubernetes: lease name %q: %v: %w", ref.Name, msgs, domain.ErrInvalidArgument)
	}
	return nil
}
