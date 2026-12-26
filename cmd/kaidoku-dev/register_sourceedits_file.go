package main

import (
	"path/filepath"

	sourceeditsfile "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceedits/file"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// 書き換えのバージョンの保存先: 参照先ごとのディレクトリに、バージョンごとの JSON と中身のハッシュを名前にしたファイルを置く
// （docs/decisions/0029-source-edit-versions.md）。ビルドに重ねるときに書き出す先（<WorkDir>/edits/<バージョンの ID>、
// usecase.Cluster.RebuildEdited）とは分ける。
func init() {
	sourceEdits.Register("file", func(env Env) (port.SourceEdits, error) {
		return sourceeditsfile.New(filepath.Join(env.WorkDir, "edit-versions"))
	})
}
