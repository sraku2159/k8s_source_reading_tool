package main

import (
	kubenodes "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/nodesimulator/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Node の模擬: client-go で Node と Lease を作って更新する（docs/experiments/0001-node-simulation.md）。
// 作るだけではクラスタに接続しない。
func init() {
	nodeSimulators.Register(kubenodes.Name, func(env Env) (port.NodeSimulator, error) {
		return kubenodes.NewNodeSimulator(kubenodes.NodeSimulatorConfig{
			Config:     kubernetesConfig(env),
			InternalIP: env.NodeIP,
			PodCIDR:    env.PodCIDR,
		})
	})
}
