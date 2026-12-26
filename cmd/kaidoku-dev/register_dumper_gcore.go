//go:build linux

package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/procdump"
)

// スナップショットのダンプの取り方: SIGSTOP で止め、gcore で取り、SIGCONT で動かす（docs/decisions/0011-snapshot-storage.md）。
// Linux でだけ登録する。gcore はプロセスに ptrace でアタッチするので、コンテナに権限が要る。作るだけでは何も動かさない。
func init() {
	dumpers.Register("gcore", func(Env) (agent.Dumper, error) { return procdump.New(procdump.Config{}), nil })
}
