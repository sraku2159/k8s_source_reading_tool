//go:build linux && (amd64 || arm64)

package main

import (
	"os"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/forkcapture"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/forksnap"
)

// 詳しく記録する関数のスナップショットの作り方: この実行ファイルの forksnap サブコマンドをヘルパーとして起動し、
// 当たったスレッドだけを止めて fork させる（docs/decisions/0019-detailed-functions.md の案G）。ヘルパーは ptrace を
// するので、コンテナに CAP_SYS_PTRACE が要る。作るだけではヘルパーを起動しない。ヘルパーの標準エラーはエージェントの
// 標準エラー（コンテナのログ）に出す。
func init() {
	forkers.Register("forksnap", func(Env) (forkcapture.Forker, error) {
		h, err := forksnap.NewHelper()
		if err != nil {
			return nil, err
		}
		h.Stderr = os.Stderr
		return forkcapture.FromHelper(h), nil
	})
}
