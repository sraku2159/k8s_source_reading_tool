package main

import (
	"path/filepath"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/codenavigator/gopls"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// 定義へのジャンプ、実装と呼び出し元: gopls を外部のプロセスとして動かす（docs/experiments/0006）。
// gopls は PATH から探す。キャッシュ（GOPLSCACHE）は作業用のディレクトリに置き、参照先のあいだで共有する。
// 作るだけでは gopls を動かさない（最初の問い合わせか Start で起動する）。
func init() {
	codeNavigators.Register(gopls.Name, func(env Env) (codeNavigatorFactory, error) {
		cache := filepath.Join(env.WorkDir, "gopls-cache")
		return func(root string) (port.CodeNavigator, error) {
			return gopls.New(gopls.Config{Root: root, Env: []string{"GOPLSCACHE=" + cache}})
		}, nil
	})
}
