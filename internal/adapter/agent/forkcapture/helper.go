package forkcapture

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/forksnap"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// ForkerFunc は、関数を Forker にする。
type ForkerFunc func(ctx context.Context, p domain.Process) (ForkSession, error)

// Fork は Forker を満たす。
func (f ForkerFunc) Fork(ctx context.Context, p domain.Process) (ForkSession, error) {
	return f(ctx, p)
}

// FromHelper は、forksnap のヘルパー（別のプロセスで ptrace をする）を Forker にする。
func FromHelper(h *forksnap.Helper) Forker {
	return ForkerFunc(func(ctx context.Context, p domain.Process) (ForkSession, error) {
		s, err := h.Fork(ctx, p)
		if err != nil {
			// *HelperSession の nil を ForkSession に入れると nil にならないので、ここで nil を返す。
			return nil, err
		}
		return s, nil
	})
}
