package main

import "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceversion"

// 参照先の Go と Kubernetes のバージョンの読み方。外から置き換えることのできる定義で、クラスタの操作、gopls、「使い方」の
// タブなど、参照先のバージョンを使う所が、いまの定義（definitions.CurrentWhole）を受け取る。
var (
	goVersionDefinition         = registerDefinitions(sourceversion.GoVersionKind())
	kubernetesVersionDefinition = registerDefinitions(sourceversion.KubeVersionKind())
)
