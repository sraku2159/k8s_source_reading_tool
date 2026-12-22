package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// デバッガ: Delve のブレークポイント。dlv は Attach のときに、対象の Go の版に合う版を mise exec で動かす
// （docs/decisions/0005）。-delve-dir があれば、その置き場の dlv を動かす（0015）。作るだけでは dlv を動かさない。
func init() {
	debuggers.Register("delve", func(env Env) (port.Debugger, error) { return delve.NewDebugger(delveConfig(env)), nil })
}
