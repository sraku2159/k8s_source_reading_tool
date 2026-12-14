//go:build linux

package ebpf

import (
	"errors"
	"fmt"

	"golang.org/x/sys/unix"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/uprobe"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// withReason は、eBPF の読み込みと uprobe の取り付けのエラーに、理由が分かれば domain の理由のエラー
// （domain.ErrTracefsMissing、domain.ErrTracingPermission）を足して包む。分からなければ err をそのまま返す
// （docs/decisions/0020-submit-when-recording-fails.md）。nil は nil のまま。
func withReason(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, uprobe.ErrNoTracefs):
		return fmt.Errorf("%w (%w)", err, domain.ErrTracefsMissing)
	case errors.Is(err, unix.EACCES), errors.Is(err, unix.EPERM):
		return fmt.Errorf("%w (%w)", err, domain.ErrTracingPermission)
	}
	return err
}
