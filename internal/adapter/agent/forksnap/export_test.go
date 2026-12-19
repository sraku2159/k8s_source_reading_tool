package forksnap

// HelperPID はテストのために、ヘルパーのプロセスの pid を返す。
func HelperPID(s *HelperSession) int { return s.cmd.Process.Pid }

// SetBeforeClone はテストのために、clone の直前に呼ぶ関数を置く。返す関数で元に戻す。
func SetBeforeClone(f func(pid, tid int)) (restore func()) {
	prev := beforeClone
	beforeClone = f
	return func() { beforeClone = prev }
}
