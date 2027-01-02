package main

import (
	"path/filepath"

	gitfetcher "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcefetcher/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// gitCacheDir は、取得の実装（sourcefetcher/git）がクローンを作るディレクトリ。そのクローンを読む登録
// （feature gate、周辺情報）も、ここから読む。場所を登録ごとに書くと、読む先が取得の実装とずれる（#101）。
func gitCacheDir(env Env) string {
	return filepath.Join(env.WorkDir, "repositories")
}

// 参照先のリポジトリ: git。
func init() {
	sourceFetchers.Register("git", func(env Env) (port.SourceFetcher, error) {
		var options []gitfetcher.Option
		if env.SourceOutput != nil {
			options = append(options, gitfetcher.WithOutput(env.SourceOutput))
		}
		if env.SourceHistory.Report != nil {
			options = append(options, gitfetcher.WithLaterHistory(gitfetcher.LaterHistory(env.SourceHistory)))
		}
		return gitfetcher.New(gitCacheDir(env), options...)
	})
}
