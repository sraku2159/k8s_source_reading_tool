package main

import "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"

// delveConfig は、env の Delve の置き場と外の定義に合わせた Delve の設定。
func delveConfig(env Env) (delve.Config, error) {
	open, err := binaries(env.Definitions)
	if err != nil {
		return delve.Config{}, err
	}
	cfg := delve.Config{Binaries: open}
	if env.DelveDir != "" {
		cfg.Launcher = delve.DirLauncher(env.DelveDir)
	}
	return cfg, nil
}
