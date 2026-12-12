package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/environment/orbstack"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// 実行環境: OrbStack の Linux マシン（orbstack.DefaultMachine）。作るだけでは orb を動かさない。
func init() {
	environments.Register(orbstack.Name, func(Env) (port.Environment, error) {
		return orbstack.New(orbstack.Config{}), nil
	})
}
