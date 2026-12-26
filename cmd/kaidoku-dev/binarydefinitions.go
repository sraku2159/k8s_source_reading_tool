package main

import "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/binfo"

// binaryDefinitions は、外から置き換えることのできる、ビルドしたバイナリの読み方。eBPF の追跡だけが使う（Delve とスナップ
// ショットのヘルパーが同じバイナリから引く関数のアドレスは、この表によらない）。eBPF の登録（register_tracer_ebpf.go）は Linux で
// だけビルドするが、up は Mac でもディレクトリを確かめるので、種類の登録はここに分ける。
var binaryDefinitions = registerDefinitions(binfo.Kind())
