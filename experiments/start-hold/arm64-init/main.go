//go:build linux

// Command arm64-init は、arm64-qemu.sh の仮想マシンの最初のプロセス。hold のテストと start-hold を動かして、電源を切る。
package main

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

func main() {
	syscall.Mount("proc", "/proc", "proc", 0, "")
	syscall.Mount("sys", "/sys", "sysfs", 0, "")
	syscall.Mount("dev", "/dev", "devtmpfs", 0, "")
	fmt.Println("tracefs:", syscall.Mount("t", "/sys/kernel/tracing", "tracefs", 0, ""))
	os.Setenv("PATH", "/bin")
	os.Setenv("KAIDOKU_HOLD_TARGET", "/bin/target")
	for _, a := range [][]string{
		{"/bin/hold.test", "-test.v", "-test.timeout=100s"},
		{"/bin/start-hold", "-target", "/bin/hold-target", "-dlv", "/bin/dlv", "-n", "3", "-methods", "waitcode"},
	} {
		c := exec.Command(a[0], a[1:]...)
		c.Stdout, c.Stderr = os.Stdout, os.Stdout
		fmt.Println("RUN", a[0], c.Run())
	}
	syscall.Reboot(syscall.LINUX_REBOOT_CMD_POWER_OFF)
}
