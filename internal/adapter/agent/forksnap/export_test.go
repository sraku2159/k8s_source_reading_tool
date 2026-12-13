package forksnap

// HelperPID はテストのために、ヘルパーのプロセスの pid を返す。
func HelperPID(s *HelperSession) int { return s.cmd.Process.Pid }
