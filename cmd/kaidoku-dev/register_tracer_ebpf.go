//go:build linux

package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// 追跡の方式: eBPF の uprobe（docs/decisions/0007-ebpf-main-tracing.md）。Linux でだけ登録する。作るだけでは
// カーネルに何も読み込まない。Delve と2つ登録されるので、使うときは -use tracer=ebpf で選ぶ。
func init() {
	tracers.Register("ebpf", func(env Env) (port.Tracer, error) {
		current, err := definitions.CurrentWhole(binaryDefinitions, env.Definitions)
		if err != nil {
			return nil, err
		}
		return ebpf.NewTracer(ebpf.Config{Binaries: current}), nil
	})
}
