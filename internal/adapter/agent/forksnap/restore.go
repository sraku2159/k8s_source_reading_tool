package forksnap

import (
	"fmt"
	"os"
)

// Restore は、プロセス pid のメモリの patches の箇所を元の機械語に戻す。int3 を置いたプロセス（ヘルパー）が
// 思いがけず終わったときに、Options.BeforePatch で受け取った箇所を、そのプロセスの親が戻すために使う。ptrace で
// 付く必要はなく、/proc/<pid>/mem に書く（CAP_SYS_PTRACE か、対象の親であることが要る）。戻すあいだに int3 に
// 当たったスレッドは救えない。
func Restore(pid int, patches []Patch) error {
	f, err := os.OpenFile(fmt.Sprintf("/proc/%d/mem", pid), os.O_RDWR, 0)
	if err != nil {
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
