package main

import (
	"path/filepath"

	gitfetcher "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcefetcher/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// 参照先のリポジトリ: git。
func init() {
	sourceFetchers.Register("git", func(env Env) (port.SourceFetcher, error) {
		return gitfetcher.New(filepath.Join(env.WorkDir, "repositories"))
	})
}
