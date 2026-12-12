package main

import (
	probebuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// 観測する箇所の定義: 実験で選んだ案の観測箇所（0002、0003、0009）。
func init() {
	probeCatalogs.Register(probebuiltin.Name, func(Env) (port.ProbeCatalog, error) { return probebuiltin.New(), nil })
}
