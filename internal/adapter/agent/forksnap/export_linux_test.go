//go:build amd64 || arm64

package forksnap

// clone の呼び直しをテストするためのもの。
const (
	CloneAttempts    = cloneAttempts
	ErrRestartNoIntr = errRestartNoIntr
)

var RetryClone = retryClone

// SetBeforeClone はテストのために、clone の直前に呼ぶ関数を置く。返す関数で元に戻す。
func SetBeforeClone(f func(pid, tid int)) (restore func()) {
	prev := beforeClone
	beforeClone = f
	return func() { beforeClone = prev }
}
