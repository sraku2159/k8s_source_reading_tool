package main

import (
	"os"
	"path/filepath"
)

// usecase に渡す、ファイルの読み書き。中心のパッケージは os を使わない（internal/archtest）。

// dirExists は、dir がディレクトリとしてあるかを返す（usecase.TraceReadingsConfig.DirExists）。
func dirExists(dir string) bool {
	info, err := os.Stat(dir)
	return err == nil && info.IsDir()
}

// writeFile は、name を置くディレクトリがなければ作ってから、data を書く（usecase.ClusterConfig.WriteFile）。
func writeFile(name string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	return os.WriteFile(name, data, 0o644)
}
