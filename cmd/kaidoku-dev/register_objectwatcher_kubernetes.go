package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// オブジェクトの変更の受け取り: client-go の dynamic client の watch。作るだけではクラスタに接続しない。
func init() {
	objectWatchers.Register(kubernetes.Name, func(env Env) (port.ObjectWatcher, error) {
		return kubernetes.NewObjectWatcher(kubernetesConfig(env))
	})
}
