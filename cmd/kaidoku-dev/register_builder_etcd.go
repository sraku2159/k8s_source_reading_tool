package main

import (
	etcdbuilder "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/etcd"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// etcdBuildDefinition は、外から置き換えることのできる、etcd のビルドの定義。
var etcdBuildDefinition = registerDefinitions(etcdbuilder.Kind())

// ビルドの方法: etcd。定義の Builder の名前で選ぶ。
func init() {
	builders.Register(etcdbuilder.Name, func(env Env) (port.Builder, error) {
		current, err := definitions.CurrentWhole(etcdBuildDefinition, env.Definitions)
		if err != nil {
			return nil, err
		}
		return withDelve(etcdbuilder.Builder{Definition: current}, env)
	})
	registerBuildCandidates(etcdbuilder.Name, etcdBuildDefinition, etcdbuilder.Definition.BuildCandidates)
}
