//go:build linux

package main

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf"
)

// -use tracer=ebpf で eBPF の実装を選べる（作るだけではカーネルに何も読み込まない）。
func TestTracerEBPF(t *testing.T) {
	tr, err := tracers.Select(Env{}, map[string]string{"tracer": "ebpf"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := tr.(*ebpf.Tracer); !ok {
		t.Errorf("-use tracer=ebpf gave %T, want *ebpf.Tracer", tr)
	}
}
