//go:build linux

package main

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/procdump"
)

// -use dumper=gcore で、止めてダンプを取る本物の実装を選べる（作るだけでは何も動かさない）。
func TestDumperGcore(t *testing.T) {
	d, err := dumpers.Select(Env{}, map[string]string{"dumper": "gcore"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := d.(*procdump.Dumper); !ok {
		t.Errorf("-use dumper=gcore gave %T, want *procdump.Dumper", d)
	}
}
