// Package web は、ビルドした UI（ui/ の vite build の出力）を Go のバイナリに埋め込む。
// ui/ は別の Go モジュールなので、Vite の出力先をこのパッケージの dist にしている（ui/vite.config.ts）。
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// UI は、UI のファイルの根を返す。まだビルドしていなければ index.html がない。
func UI() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // "dist" は埋め込み済みなので起きない。
	}
	return sub
}
