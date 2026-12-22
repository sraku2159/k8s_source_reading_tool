package main

import (
	kubebuilder "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// ビルドの方法: Kubernetes の make（DBG=1）。定義の Builder の名前で選ぶ。
func init() {
	builders.Register(kubebuilder.Name, func(Env) (port.Builder, error) { return kubebuilder.Builder{Definition: kubebuilder.Builtin()}, nil })
	registerBuildCandidates(kubebuilder.Name, kubebuilder.Builtin().BuildCandidates)
}
