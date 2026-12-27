package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
)

// app.wait は、状態の配信、Node の模擬の維持、リーダーの見張り、古いトレースの整理、残ったトレースの完了のどれか1つでも続いていれば戻らない（run と
// serveBackendBox のどちらの道も、止めるときにこれを呼ぶ）。1つずつ、ほかを終えた状態で確かめる。
func TestAppWaitWaitsForEverythingItStarted(t *testing.T) {
	for _, running := range []string{"relay", "keeping", "watchingLeader", "pruning", "finishing"} {
		t.Run(running, func(t *testing.T) {
			relay := make(chan error, 1)
			keeping := make(chan struct{})
			watchingLeader := make(chan struct{})
			pruning := make(chan struct{})
			finishing := make(chan struct{})
			finish := map[string]func(){
				"relay":          func() { relay <- nil; close(relay) },
				"keeping":        func() { close(keeping) },
				"watchingLeader": func() { close(watchingLeader) },
				"pruning":        func() { close(pruning) },
				"finishing":      func() { close(finishing) },
			}
			for name, f := range finish {
				if name != running {
					f()
				}
			}
			a := &app{api: &httpapi.Server{}, relay: relay, keeping: keeping, watchingLeader: watchingLeader, pruning: pruning, finishing: finishing}
			done := make(chan struct{})
			go func() {
				defer close(done)
				a.wait(t.Context(), slog.New(slog.DiscardHandler))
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
	finishing := make(chan struct{})
	close(finishing)
	var buf bytes.Buffer
	a := &app{api: &httpapi.Server{}, relay: relay, keeping: keeping, watchingLeader: watchingLeader, pruning: pruning, finishing: finishing}
	a.wait(t.Context(), slog.New(slog.NewTextHandler(&buf, nil)))
	if got := buf.String(); !strings.Contains(got, "relay component states") || !strings.Contains(got, "publish failed") {
		t.Errorf("log = %q, want the relay error", got)
	}
}

// 終わらない処理があっても、上限で戻り、何が終わっていないかをログに出す。戻らないと、子プロセスやデバッガの後始末に進めない。
func TestAppWaitGivesUpAtTheDeadline(t *testing.T) {
	closed := make(chan struct{})
	close(closed)
	stuck := make(chan struct{})
	relay := make(chan error, 1)
	relay <- nil
	var buf bytes.Buffer
	a := &app{api: &httpapi.Server{}, relay: relay, keeping: closed, watchingLeader: stuck, pruning: closed, finishing: closed}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.wait(ctx, slog.New(slog.NewTextHandler(&buf, nil)))
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("wait did not return at the deadline")
	}
	if got := buf.String(); strings.Count(got, "running=") != 1 || !strings.Contains(got, "the watch for lost leadership") {
		t.Errorf("log = %q, want only the watch for lost leadership", got)
	}
}
