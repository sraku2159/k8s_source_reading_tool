package main

import (
	kubeleases "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/leaseremover/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Lease を消す: kube-apiserver の Lease を DELETE で消す（docs/experiments/0005-breakpoint-lease.md の案C）。
// 作るだけではクラスタに接続しない。
func init() {
	leaseRemovers.Register(kubeleases.Name, func(env Env) (port.LeaseRemover, error) {
		return kubeleases.NewLeaseRemover(kubernetesConfig(env))
	})
}
