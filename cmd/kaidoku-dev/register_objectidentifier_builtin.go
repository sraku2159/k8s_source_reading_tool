package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectidentifier/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// 組み込みのオブジェクトの読み方: 組み込みの観測する箇所が読む値（namespace、name、uid、ownerUID、etcd と workqueue の
// キー）から、イベントが指すオブジェクトを読む（docs/decisions/0016-trace-filtering.md）。
func init() {
	objectIdentifiers.Register(builtin.Name, func(Env) (port.ObjectIdentifier, error) { return builtin.Identifier{}, nil })
}
