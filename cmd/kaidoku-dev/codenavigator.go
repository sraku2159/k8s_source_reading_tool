package main

import "github.com/sraku2159/k8s_source_reading_tool/internal/core/port"

// codeNavigatorFactory は、参照先の作業ツリー（root、絶対パス）ごとに port.CodeNavigator を作る。
// port.CodeNavigator はリポジトリからの相対パスで位置を受け取るので、1つの CodeNavigator は1つの作業ツリーを
// 受け持つ。参照先を切り替えたり、2つの参照先を並べたりするときは、参照先ごとに作る（docs/experiments/0006）。
type codeNavigatorFactory func(root string) (port.CodeNavigator, error)
