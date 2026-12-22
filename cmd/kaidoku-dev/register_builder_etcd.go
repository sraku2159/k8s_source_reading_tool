package main

import (
	etcdbuilder "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/etcd"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// ビルドの方法: etcd。定義の Builder の名前で選ぶ。
func init() {
	builders.Register(etcdbuilder.Name, func(Env) (port.Builder, error) { return etcdbuilder.Builder{Definition: etcdbuilder.Builtin()}, nil })
	registerBuildCandidates(etcdbuilder.Name, etcdbuilder.Builtin().BuildCandidates)
}
