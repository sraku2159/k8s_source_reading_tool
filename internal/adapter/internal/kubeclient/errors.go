package kubeclient

import (
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// MapError は、kube-apiserver のエラーを domain のエラーで包む。
func MapError(err error) error {
	switch {
	case apierrors.IsNotFound(err):
		return fmt.Errorf("%w: %w", domain.ErrNotFound, err)
	case apierrors.IsAlreadyExists(err):
		return fmt.Errorf("%w: %w", domain.ErrAlreadyExists, err)
	case apierrors.IsInvalid(err), apierrors.IsBadRequest(err):
		return fmt.Errorf("%w: %w", domain.ErrInvalidArgument, err)
	default:
		return err
	}
}
