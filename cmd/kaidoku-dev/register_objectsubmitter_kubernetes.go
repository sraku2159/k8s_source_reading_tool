package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// オブジェクトの送信: client-go の dynamic client。作るだけではクラスタに接続しない。
func init() {
	objectSubmitters.Register(kubernetes.Name, func(env Env) (port.ObjectSubmitter, error) {
		return kubernetes.NewSubmitter(kubernetesConfig(env))
	})
}
