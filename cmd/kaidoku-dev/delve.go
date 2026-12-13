package main

import "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"

// delveConfig は、env の Delve の置き場に合わせた Delve の起動の設定。
func delveConfig(env Env) delve.Config {
	if env.DelveDir == "" {
		return delve.Config{}
	}
	return delve.Config{Launcher: delve.DirLauncher(env.DelveDir)}
}
