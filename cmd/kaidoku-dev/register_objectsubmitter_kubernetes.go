package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	kubesubmitter "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectsubmitter/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// newObjectAPI が、記録の起点の namespace を送信した先にそろえるのに使う（Issue #948）。
var _ httpapi.NamespaceResolver = (*kubesubmitter.Submitter)(nil)

// オブジェクトの送信: client-go の dynamic client。作るだけではクラスタに接続しない。
func init() {
	objectSubmitters.Register(kubesubmitter.Name, func(env Env) (port.ObjectSubmitter, error) {
		return kubesubmitter.NewSubmitter(kubernetesConfig(env))
	})
}
