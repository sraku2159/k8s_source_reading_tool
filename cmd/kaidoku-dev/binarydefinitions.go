package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/binfo"
)

// binaryDefinitions は、外から置き換えることのできる、Go のバイナリの読み方。eBPF の追跡、Delve のブレークポイント、詳しく
// 記録する関数のスナップショットが同じ読み方を使う（関数の入口の番地をそろえるため）。
var binaryDefinitions = registerDefinitions(binfo.Kind())

// binaries は、置き場 s の外の定義を重ねた、いまの読み方でバイナリを開くもの。
func binaries(s *definitions.Store) (binfo.Opener, error) { return binaryDefinitions.CurrentWhole(s) }
