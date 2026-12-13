package main

import (
	kubesubmitter "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectsubmitter/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// オブジェクトの送信: client-go の dynamic client。作るだけではクラスタに接続しない。
func init() {
	objectSubmitters.Register(kubesubmitter.Name, func(env Env) (port.ObjectSubmitter, error) {
		return kubesubmitter.NewSubmitter(kubernetesConfig(env))
	})
}
