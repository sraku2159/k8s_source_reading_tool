// Package credtest は、AgentCredentialIssuer の実装のテストで使う構成の定義。
package credtest

import "github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"

// Definition は、コンポーネント、バックエンド、ビルドをそれぞれ別のコンテナに置く定義を返す。
func Definition() domain.RuntimeDefinition {
	box := func(name string, w domain.Workload) domain.Box {
		return domain.Box{Name: name, Kind: domain.BoxContainer, Provider: "containers", Image: "kaidoku-dev:dev", Workloads: []domain.Workload{w}}
	}
	return domain.RuntimeDefinition{
		Name:     "kaidoku",
		Topology: domain.Topology{Replicas: map[domain.ComponentName]int{"etcd": 1}},
		Placement: []domain.Box{
			box("etcd-0", domain.ComponentWorkload("etcd", 0)),
			box("backend", domain.Workload{Kind: domain.WorkloadBackend}),
			box("build", domain.Workload{Kind: domain.WorkloadBuild}),
		},
		Network:   "kaidoku",
		AgentPort: 7070,
		UIPort:    8080,
	}
}
