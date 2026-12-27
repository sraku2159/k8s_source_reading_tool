package forksnap

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"syscall"
)

// Restore は、プロセス pid のメモリの patches の箇所を元の機械語に戻す。int3 を置いたプロセス（ヘルパー）が
// 思いがけず終わったときに、Options.BeforePatch で受け取った箇所を、そのプロセスの親が戻すために使う。ptrace で
// 付く必要はなく、/proc/<pid>/mem に書く（CAP_SYS_PTRACE か、対象の親であることが要る）。戻すあいだに int3 に
// 当たったスレッドは救えない。pid がもう終わっていれば、戻すものがないので、syscall.ESRCH を包んで返す。
func Restore(pid int, patches []Patch) error {
	f, err := os.OpenFile(fmt.Sprintf("/proc/%d/mem", pid), os.O_RDWR, 0)
	if err != nil {
		if exited(pid) {
			// 終わって、親がまだ回収していないプロセスを root でない利用者が開くと、EACCES になる。
			err = errors.Join(err, syscall.ESRCH)
		}
		return fmt.Errorf("forksnap: restore: %w", err)
	}
	defer f.Close()
	for _, p := range patches {
		if _, err := f.WriteAt(p.Orig, int64(p.Addr)); err != nil {
			return fmt.Errorf("forksnap: restore %#x in %d: %w", p.Addr, pid, err)
		}
	}
	return nil
}

// exited は、プロセス pid が終わっているか（親がまだ回収していないものを含む）を返す。
func exited(pid int) bool {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH)
	}
	// "pid (名前) 状態 ..." の形。名前には括弧も入りうる。
	_, state, ok := bytes.Cut(b[max(bytes.LastIndexByte(b, ')'), 0):], []byte(" "))
	return ok && len(state) > 0 && (state[0] == 'Z' || state[0] == 'X')
}
