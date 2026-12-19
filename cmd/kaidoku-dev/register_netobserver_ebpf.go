//go:build linux

package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/netobserver/ebpf"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// 接続の観測の方式: netfilter のフックの BPF（docs/decisions/0030-service-access-events.md）。Linux でだけ登録する。
// 作るだけではカーネルに何も読み込まない。箱のエージェントが -use netobserver=ebpf で選び、箱に置いた
// コンポーネント（-component）のコンテナの network namespace、つまり自分の network namespace に取り付ける。
func init() {
	netObservers.Register("ebpf", func(env Env) (port.NetObserver, error) {
		return ebpf.New(ebpf.Config{Components: env.Components}), nil
	})
}
