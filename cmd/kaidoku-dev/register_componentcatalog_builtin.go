package main

import (
	componentbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// コンポーネントの定義: フェーズ1のコントロールプレーンの4つ。
func init() {
	componentCatalogs.Register(componentbuiltin.Name, func(Env) (port.ComponentCatalog, error) {
		return componentbuiltin.New(componentbuiltin.ControlPlane()...)
	})
}
