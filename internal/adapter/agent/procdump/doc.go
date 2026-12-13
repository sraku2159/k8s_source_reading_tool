// Package procdump は、Box の中のプロセスを SIGSTOP で止め、gcore でコアダンプを取り、SIGCONT で動かす
// （agent.Dumper。docs/decisions/0011-snapshot-storage.md、docs/experiments/0010-ebpf-uprobe.md の「全部を1回の kill で SIGSTOP し、止めたまま
// 取って SIGCONT」）。Linux でだけ動く（ほかの OS では中身がない）。
package procdump
