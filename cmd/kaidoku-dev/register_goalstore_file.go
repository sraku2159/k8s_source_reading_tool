package main

import (
	"path/filepath"

	goalstorefile "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/goalstore/file"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// ゴールの保存先: <WorkDir>/goals/<ゴールの ID>/goal.json（docs/decisions/0031-goal-store.md の案1）。
func init() {
	goalStores.Register("file", func(env Env) (port.GoalStore, error) {
		return goalstorefile.New(filepath.Join(env.WorkDir, "goals"))
	})
}
