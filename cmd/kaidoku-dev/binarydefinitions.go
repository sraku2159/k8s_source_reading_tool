package main

import "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/binfo"

// binaryDefinitions は、外から置き換えることのできる、ビルドしたバイナリの読み方。eBPF の追跡だけが使う（Delve とスナップ
// ショットのヘルパーが同じバイナリから引く関数の番地は、この表によらない）。eBPF の登録（register_tracer_ebpf.go）は Linux で
// だけビルドするが、up は Mac でも置き場を確かめるので、種類の登録はここに分ける。
var binaryDefinitions = registerDefinitions(binfo.Kind())
