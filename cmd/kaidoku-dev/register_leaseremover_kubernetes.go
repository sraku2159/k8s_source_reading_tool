package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Lease を消す: kube-apiserver の Lease を DELETE で消す（docs/experiments/0005-breakpoint-lease.md の案C）。
// 作るだけではクラスタに接続しない。
func init() {
	leaseRemovers.Register(kubernetes.Name, func(env Env) (port.LeaseRemover, error) {
		return kubernetes.NewLeaseRemover(kubernetesConfig(env))
	})
}
