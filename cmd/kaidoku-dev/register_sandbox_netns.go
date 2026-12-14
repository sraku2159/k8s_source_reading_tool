//go:build linux

package main

import (
	"fmt"
	"net/netip"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/sandboxnet"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Pod のサンドボックスの作り方: Box の中に network namespace と veth を作る（docs/decisions/0024-pod-sandbox-and-node-runtime.md）。
// Linux でだけ登録する。Box に pod-network の権限（CAP_NET_ADMIN、CAP_SYS_ADMIN、ip_forward）が要るので、
// -use sandbox=netns と -pod-cidr を指定したときだけ使う。作るだけでは namespace を作らない。
func init() {
	sandboxes.Register("netns", func(env Env) (agent.SandboxAPI, error) {
		cidr, err := netip.ParsePrefix(env.PodCIDR)
		if err != nil {
			return nil, fmt.Errorf("sandbox netns: -pod-cidr %q: %w", env.PodCIDR, domain.ErrInvalidArgument)
		}
		return sandboxnet.New(sandboxnet.Config{PodCIDR: cidr})
	})
}
