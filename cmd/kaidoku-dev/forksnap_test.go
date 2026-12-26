package main

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/forksnap"
)

// エージェントが起動するヘルパーの引数の先頭と、run が選ぶサブコマンドの名前がそろっていること。
func TestForksnapHelperUsesTheSubcommand(t *testing.T) {
	h, err := forksnap.NewHelper()
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Args) == 0 || h.Args[0] != forksnapCommand {
		t.Fatalf("helper args = %q, want the first to be %q", h.Args, forksnapCommand)
	}
}

// run は forksnap を RunHelper に渡す（-pid と -binary がなければ RunHelper のエラーが返る）。
func TestRunForksnapReachesTheHelper(t *testing.T) {
	err := run(context.Background(), []string{forksnapCommand}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "-pid and -binary are required") {
		t.Fatalf("run forksnap = %v, want the helper's missing-argument error", err)
	}
}
