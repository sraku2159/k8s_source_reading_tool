package kubernetes

import (
	"context"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// LeaseRemover は port.LeaseRemover の実装。kube-apiserver の Lease（coordination.k8s.io/v1）を DELETE で消す。
type LeaseRemover struct {
	conn *connection
}

var _ port.LeaseRemover = (*LeaseRemover)(nil)

// NewLeaseRemover は LeaseRemover を返す。作るだけではクラスタに接続しない。
func NewLeaseRemover(cfg Config) (*LeaseRemover, error) {
	conn, err := newConnection(cfg)
	if err != nil {
		return nil, err
	}
	return &LeaseRemover{conn: conn}, nil
}

// RemoveLease は port.LeaseRemover を満たす。なかった Lease（404）は消せたものとして扱う。
func (r *LeaseRemover) RemoveLease(ctx context.Context, ref domain.LeaseRef) error {
	if err := validLeaseRef(ref); err != nil {
		return err
	}
	cl, err := r.conn.clients()
	if err != nil {
		return err
	}
	err = cl.dynamic.Resource(leasesGVR).Namespace(ref.Namespace).Delete(ctx, ref.Name, metav1.DeleteOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("kubernetes: delete lease %s/%s: %w", ref.Namespace, ref.Name, err)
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
