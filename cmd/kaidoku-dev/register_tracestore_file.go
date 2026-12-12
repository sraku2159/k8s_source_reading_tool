package main

import (
	"path/filepath"

	tracestorefile "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/file"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// トレースの保存先: トレースごとのディレクトリと JSON Lines（docs/decisions/0001-tech-stack.md の「決めたこと」の9）。
func init() {
	traceStores.Register("file", func(env Env) (port.TraceStore, error) {
		return tracestorefile.New(filepath.Join(env.WorkDir, "traces"))
	})
}
