//go:build linux

package forkcapture

import (
	"errors"
	"fmt"
	"syscall"
)

// Kill は、スナップショット（このプロセスの子として作られた、止まっている子のプロセス）を SIGKILL して回収する。スナップショットは
// clone(CLONE_PARENT) で作られるので、親はエージェント（forksnap の package doc）。
func Kill(pid int) error {
	if pid <= 0 {
		return fmt.Errorf("forkcapture: invalid PID %d", pid)
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("forkcapture: kill %d: %w", pid, err)
	}
	for {
		_, err := syscall.Wait4(pid, nil, 0, nil)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil && !errors.Is(err, syscall.ECHILD) {
			return fmt.Errorf("forkcapture: wait %d: %w", pid, err)
		}
		return nil
	}
}
