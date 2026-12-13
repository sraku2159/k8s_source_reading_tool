package main

import (
	kubewatcher "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectwatcher/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// オブジェクトの変更の受け取り: client-go の dynamic client の watch。作るだけではクラスタに接続しない。
func init() {
	objectWatchers.Register(kubewatcher.Name, func(env Env) (port.ObjectWatcher, error) {
		return kubewatcher.NewObjectWatcher(kubernetesConfig(env))
	})
}
