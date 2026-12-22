package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
)

// ダンプの開き方: dlv core（docs/decisions/0011-snapshot-storage.md の「決めたこと」の2）。dlv はダンプを開くときに、
// ダンプを取ったバイナリの Go の版に合う版を mise exec で動かす（docs/decisions/0005）。
// -delve-dir があれば、その置き場の dlv を動かす（0015）。作るだけでは dlv を動かさない。
func init() {
	dumpOpeners.Register("delve", func(env Env) (agent.DumpOpener, error) {
		cfg, err := delveConfig(env)
		if err != nil {
			return nil, err
		}
		return delve.NewCoreOpener(cfg), nil
	})
}
