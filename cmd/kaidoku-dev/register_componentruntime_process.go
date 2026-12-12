package main

import (
	"path/filepath"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// コンポーネントをバックエンドの子プロセスとしてビルドし、起動する実装。置き場は作業用のディレクトリの下。
// 証明書の書き出し方はまだないので、証明書の要るコンポーネントは起動できない。
func init() {
	componentRuntimes.Register(process.Name, func(env Env) (port.ComponentRuntime, error) {
		return process.New(process.Config{
			Dir:     filepath.Join(env.WorkDir, "componentruntime"),
			Catalog: env.Catalog,
		})
	})
}
