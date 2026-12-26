// Package ptracer は、プロセスに ptrace でアタッチしているプロセス（デバッガなど）を、Linux の /proc から調べる。
//
// ptrace は1つのプロセスに1つしか付けられない。アタッチしているプロセスが受け取るまで、終わったプロセスの親は終わりを待てない
// （https://man7.org/linux/man-pages/man2/ptrace.2.html）。アタッチできないときや、止め終わらないときに、何が原因かを
// 出すのに使う。
package ptracer

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Tracer は、ほかのプロセスにアタッチしているプロセス。
type Tracer struct {
	PID int
	// Name は、プロセスの名前（/proc/<PID>/comm）。読めなければ空。
	Name string
}

func (t Tracer) String() string {
	if t.Name == "" {
		return fmt.Sprintf("process %d", t.PID)
	}
	return fmt.Sprintf("process %d (%s)", t.PID, t.Name)
}

// Of は、プロセス pid にアタッチしているプロセスを返す。アタッチしているものがないか、調べられなければ（もうない、Linux ではない）
// false を返す。
func Of(pid int) (Tracer, bool) {
	status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return Tracer{}, false
	}
	tracer := tracerPID(string(status))
	if tracer == 0 {
		return Tracer{}, false
	}
	// 調べているあいだに終わると読めない。PID だけを返す。
	name, _ := os.ReadFile(fmt.Sprintf("/proc/%d/comm", tracer))
	return Tracer{PID: tracer, Name: strings.TrimSpace(string(name))}, true
}

// tracerPID は、/proc/<pid>/status の中身 status から TracerPid の値を返す。なければ 0。
func tracerPID(status string) int {
	for line := range strings.Lines(status) {
		if v, ok := strings.CutPrefix(line, "TracerPid:"); ok {
			pid, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil {
				return 0
			}
			return pid
		}
	}
	return 0
}
