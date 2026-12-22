package main

import (
	kubebuilder "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// kubernetesBuildDefinition は、外から置き換えることのできる、Kubernetes のビルドの定義。
var kubernetesBuildDefinition = registerDefinitions(kubebuilder.Kind())

// ビルドの方法: Kubernetes の make（DBG=1）。定義の Builder の名前で選ぶ。
func init() {
	builders.Register(kubebuilder.Name, func(env Env) (port.Builder, error) {
		current, err := definitions.CurrentWhole(kubernetesBuildDefinition, env.Definitions)
		if err != nil {
			return nil, err
		}
		return withDelve(kubebuilder.Builder{Definition: current}, env)
	})
	registerBuildCandidates(kubebuilder.Name, kubernetesBuildDefinition, kubebuilder.Definition.BuildCandidates)
}
