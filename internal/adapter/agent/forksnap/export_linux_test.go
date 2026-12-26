//go:build amd64 || arm64

package forksnap

import "syscall"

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

// SetAfterHold はテストのために、スレッドのシグナルをブロックした直後に呼ぶ関数を置く。返す関数で元に戻す。
func SetAfterHold(f func()) (restore func()) {
	prev := afterHold
	afterHold = f
	return func() { afterHold = prev }
}

// SetAfterNotify はテストのために、当たりを知らせた直後に呼ぶ関数を置く。返す関数で元に戻す。
func SetAfterNotify(f func()) (restore func()) {
	prev := afterNotify
	afterNotify = f
	return func() { afterNotify = prev }
}

// SetBeforeDetach はテストのために、外すスレッドを止めた直後に呼ぶ関数を置く。返す関数で元に戻す。
func SetBeforeDetach(f func(pid, tid int)) (restore func()) {
	prev := beforeDetach
	beforeDetach = f
	return func() { beforeDetach = prev }
}

// BlockSignals は、止まっているスレッド tid に sigs をブロックさせる。
func BlockSignals(tid int, sigs ...syscall.Signal) error {
	return setBlockedSignals(tid, signalsOf(sigs...))
}
