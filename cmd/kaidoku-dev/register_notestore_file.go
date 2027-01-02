package main

import (
	"path/filepath"

	notestorefile "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/notestore/file"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// メモの保存先: <WorkDir>/notes/<メモの ID>/note.json（docs/decisions/0043-notes.md）。
func init() {
	noteStores.Register("file", func(env Env) (port.NoteStore, error) {
		return notestorefile.New(filepath.Join(env.WorkDir, "notes"))
	})
}
