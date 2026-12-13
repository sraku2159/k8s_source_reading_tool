package main

import (
	gitbrowser "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// ソースコードの閲覧（ファイルの中身と permalink）: 取得の実装（sourcefetcher/git）が gitCacheDir に作るクローンを、
// git の CLI で読む（sourcebrowser/git）。作業ツリーを参照先にしたときは、その作業ツリーを読む。
func init() {
	sourceBrowsers.Register("git", func(env Env) (port.SourceBrowser, error) {
		return gitbrowser.New(gitCacheDir(env))
	})
}
