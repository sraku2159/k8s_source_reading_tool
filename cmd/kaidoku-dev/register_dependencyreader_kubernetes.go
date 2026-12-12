package main

import (
	kubereader "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/dependencyreader/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// 依存の情報の読み方: Kubernetes の build/dependencies.yaml。ソースの定義の DependencyRule.Reader の名前で選ぶ。
func init() {
	dependencyReaders.Register(kubereader.Name, func(Env) (port.DependencyReader, error) { return kubereader.Reader{}, nil })
}
