package main

import (
	"context"
	"io"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/forksnap"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/binfo"
)

// forksnapCommand は、写しのヘルパー（forksnap.RunHelper）を動かすサブコマンドの名前。エージェントは
// forksnap.NewHelper で、自分の実行ファイルをこのサブコマンドで起動する
// （`kaidoku-dev forksnap [-definitions DIR] -pid N -binary PATH`）。
const forksnapCommand = "forksnap"

// runForksnap は、stdin からエージェントの要求を読み、stdout に知らせを書く。args はサブコマンドの名前を除いた引数。
func runForksnap(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	return forksnap.RunHelper(ctx, args, func(dir string) (binfo.Opener, error) {
		return binaries(definitions.Open(dir))
	}, stdin, stdout)
}

// forksnapDefinitionArgs は、ヘルパーに s と同じ置き場の外の定義を読ませる引数。外の定義を渡していなければ空。
func forksnapDefinitionArgs(s *definitions.Store) []string {
	if s.Dir() == "" {
		return nil
	}
	return []string{"-definitions", s.Dir()}
}
