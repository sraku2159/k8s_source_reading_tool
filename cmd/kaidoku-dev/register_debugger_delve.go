package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// デバッガ: Delve のブレークポイント。dlv は Attach のときに、対象の Go のバージョンに対応する dlv を mise exec で動かす
// （docs/decisions/0005）。-delve-dir があれば、そのディレクトリの dlv を動かす（0015）。作るだけでは dlv を動かさない。
func init() {
	debuggers.Register("delve", func(env Env) (port.Debugger, error) {
		cfg, err := delveConfig(env)
		if err != nil {
			return nil, err
		}
		return delve.NewDebugger(cfg), nil
	})
}
