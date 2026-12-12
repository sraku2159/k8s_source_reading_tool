package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// デバッガ: Delve のブレークポイント。dlv は Attach のときに、対象の Go の版に合う版を mise exec で動かす
// （docs/decisions/0005）。作るだけでは dlv を動かさない。
func init() {
	debuggers.Register("delve", func(Env) (port.Debugger, error) { return delve.NewDebugger(delve.Config{}), nil })
}
