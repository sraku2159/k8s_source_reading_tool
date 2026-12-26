package main

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
)

// app.wait は、状態の配信、Node の模擬の維持、リーダーの見張りのどれか1つでも続いていれば戻らない（run と
// serveBackendBox のどちらの道も、止めるときにこれを呼ぶ）。1つずつ、ほかの2つを終えた状態で確かめる。
func TestAppWaitWaitsForEverythingItStarted(t *testing.T) {
	for _, running := range []string{"relay", "keeping", "watchingLeader", "pruning"} {
		t.Run(running, func(t *testing.T) {
			relay := make(chan error, 1)
			keeping := make(chan struct{})
			watchingLeader := make(chan struct{})
			pruning := make(chan struct{})
			finish := map[string]func(){
				"relay":          func() { relay <- nil; close(relay) },
				"keeping":        func() { close(keeping) },
				"watchingLeader": func() { close(watchingLeader) },
				"pruning":        func() { close(pruning) },
			}
			for name, f := range finish {
				if name != running {
					f()
				}
			}
			a := &app{api: &httpapi.Server{}, relay: relay, keeping: keeping, watchingLeader: watchingLeader, pruning: pruning}
			done := make(chan struct{})
			go func() {
				defer close(done)
				a.wait(slog.New(slog.DiscardHandler))
			}()
			select {
			case <-done:
				t.Fatalf("wait returned while %s was running", running)
			case <-time.After(50 * time.Millisecond):
			}
			finish[running]()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatalf("wait did not return after %s ended", running)
			}
		})
	}
}

// 状態の配信のエラーはログに出す。
func TestAppWaitLogsTheRelayError(t *testing.T) {
	relay := make(chan error, 1)
	relay <- errors.New("publish failed")
	keeping := make(chan struct{})
	watchingLeader := make(chan struct{})
	pruning := make(chan struct{})
	close(keeping)
	close(watchingLeader)
	close(pruning)
	var buf bytes.Buffer
	a := &app{api: &httpapi.Server{}, relay: relay, keeping: keeping, watchingLeader: watchingLeader, pruning: pruning}
	a.wait(slog.New(slog.NewTextHandler(&buf, nil)))
	if got := buf.String(); !strings.Contains(got, "relay component states") || !strings.Contains(got, "publish failed") {
		t.Errorf("log = %q, want the relay error", got)
	}
}
