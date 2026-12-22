package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	kubereader "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/dependencyreader/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// dependencyDefinition は、外から置き換えることのできる、依存のバージョンの読み方の定義。
var dependencyDefinition = registerDefinitions(kubereader.Kind())

// 依存の情報の読み方: Kubernetes の build/dependencies.yaml など。ソースの定義の DependencyRule.Reader の名前で選ぶ。
func init() {
	dependencyReaders.Register(kubereader.Name, func(env Env) (port.DependencyReader, error) {
		current, err := definitions.CurrentWhole(dependencyDefinition, env.Definitions)
		if err != nil {
			return nil, err
		}
		return kubereader.New(current), nil
	})
}
