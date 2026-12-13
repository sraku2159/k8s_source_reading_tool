package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Node の模擬: client-go で Node と Lease を作って更新する（docs/experiments/0001-node-simulation.md）。
// 作るだけではクラスタに接続しない。
func init() {
	nodeSimulators.Register(kubernetes.Name, func(env Env) (port.NodeSimulator, error) {
		return kubernetes.NewNodeSimulator(kubernetes.NodeSimulatorConfig{Config: kubernetesConfig(env)})
	})
}
