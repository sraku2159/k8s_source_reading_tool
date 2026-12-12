package main

import (
	sourcebuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcecatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// ソースの定義: kubernetes と、その build/dependencies.yaml に従う etcd。
func init() {
	sourceCatalogs.Register(sourcebuiltin.Name, func(Env) (port.SourceCatalog, error) {
		return sourcebuiltin.New(sourcebuiltin.Sources()...)
	})
}
