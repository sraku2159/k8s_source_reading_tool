package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
)

// delveDefinition は、外から置き換えることのできる、使う Delve のバージョンの定義。
var delveDefinition = registerDefinitions(delve.Kind())

// delveConfig は、env の Delve の置き場と定義に合わせた Delve の起動の設定。
func delveConfig(env Env) (delve.Config, error) {
	current, err := definitions.CurrentWhole(delveDefinition, env.Definitions)
	if err != nil {
		return delve.Config{}, err
	}
	cfg := delve.Config{Definition: current}
	if env.DelveDir != "" {
		cfg.Launcher = delve.DirLauncher(env.DelveDir)
	}
	return cfg, nil
}
