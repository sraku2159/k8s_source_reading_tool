package httpapi_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/eventpublisher/eventrpc"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	objectsubmitterfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectsubmitter/fake"
	objecttypesourcefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objecttypesource/fake"
	tracestorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// stubLogs は port.LogSource の偽物。Logs を呼ぶと、それまでの行（past）を流してから、push した行を流す。
// 知らない名前には domain.ErrNotFound を返す。
type stubLogs struct {
	mu    sync.Mutex
	past  map[logKey][]domain.LogLine
	subs  map[logKey]chan domain.LogLine
	known map[domain.ComponentName]bool
}

type logKey struct {
	name domain.ComponentName
	kind domain.LogKind
}

func newStubLogs() *stubLogs {
	return &stubLogs{
		past:  map[logKey][]domain.LogLine{},
		subs:  map[logKey]chan domain.LogLine{},
		known: map[domain.ComponentName]bool{"etcd": true, "kube-apiserver": true},
	}
}

func (s *stubLogs) Logs(ctx context.Context, name domain.ComponentName, kind domain.LogKind) (<-chan domain.LogLine, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.known[name] {
		return nil, fmt.Errorf("stub logs: %q: %w", name, domain.ErrNotFound)
	}
	k := logKey{name, kind}
	ch := make(chan domain.LogLine, len(s.past[k])+1024)
	for _, l := range s.past[k] {
		ch <- l
	}
	s.subs[k] = ch
	go func() {
		<-ctx.Done()
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.subs[k] == ch {
			delete(s.subs, k)
			close(ch)
		}
	}()
	return ch, nil
}

// push は、開いている流れに行を足す。流れがなければ、それまでの行に足す。
func (s *stubLogs) push(name domain.ComponentName, kind domain.LogKind, texts ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := logKey{name, kind}
	for _, t := range texts {
		l := domain.LogLine{Component: name, Kind: kind, Time: time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC), Text: t}
		if ch, ok := s.subs[k]; ok {
			ch <- l
		} else {
			s.past[k] = append(s.past[k], l)
		}
	}
}

// end は、開いている流れを閉じる（ログの元が終わったとき）。
func (s *stubLogs) end(name domain.ComponentName, kind domain.LogKind) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := logKey{name, kind}
	if ch, ok := s.subs[k]; ok {
		delete(s.subs, k)
		close(ch)
	}
}

// opened は、name と kind の流れが開いているかどうか。
func (s *stubLogs) opened(name domain.ComponentName, kind domain.LogKind) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.subs[logKey{name, kind}]
	return ok
}

// readLines は、流れから応答を読み、空でない応答の行の文字を want 行そろうまで集める。空の応答の数も返す。
func readLines(t *testing.T, stream *connect.ServerStreamForClient[uiv1.WatchLogsResponse], want int) (texts []string, empty int) {
	t.Helper()
	for len(texts) < want {
		if !stream.Receive() {
			t.Fatalf("stream ended after %v: %v", texts, stream.Err())
		}
		lines := stream.Msg().GetLines()
		if len(lines) == 0 {
			empty++
		}
		for _, l := range lines {
			texts = append(texts, l.GetText())
			if !l.GetTime().AsTime().Equal(time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)) {
				t.Errorf("line %q has time %v", l.GetText(), l.GetTime().AsTime())
			}
		}
	}
	return texts, empty
}

// WatchLogs は、開いた時点までの行を流したあと、増えた行を届いた順に流す。種類の違う行は流さない。
func TestWatchLogsSendsPastThenNewLines(t *testing.T) {
	f := newFixture(t)
	f.logs.push("etcd", domain.LogBuild, "go build ./...", "compiling")
	f.logs.push("etcd", domain.LogRun, "not this one")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stream, err := f.clusterClient().WatchLogs(ctx, connect.NewRequest(&uiv1.WatchLogsRequest{Component: "etcd", Kind: "build"}))
	if err != nil {
		t.Fatal(err)
	}
	if !stream.Receive() || len(stream.Msg().GetLines()) != 0 {
		t.Fatalf("first response = %v, %v; want an empty one", stream.Msg(), stream.Err())
	}
	got, _ := readLines(t, stream, 2)
	f.logs.push("etcd", domain.LogBuild, "linking", "done")
	more, _ := readLines(t, stream, 2)
	got = append(got, more...)
	want := []string{"go build ./...", "compiling", "linking", "done"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("lines = %q, want %q", got, want)
	}
}

// 何も増えないあいだも、空の応答を一定の間隔で送り、閉じたら流れを終える。閉じると元の流れも閉じる。
func TestWatchLogsHeartbeatAndEnd(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stream, err := f.clusterClient().WatchLogs(ctx, connect.NewRequest(&uiv1.WatchLogsRequest{Component: "kube-apiserver", Kind: "run"}))
	if err != nil {
		t.Fatal(err)
	}
	empties := 0
	for empties < 3 {
		if !stream.Receive() {
			t.Fatalf("stream ended: %v", stream.Err())
		}
		if len(stream.Msg().GetLines()) != 0 {
			t.Fatalf("unexpected lines: %v", stream.Msg())
		}
		empties++
	}
	f.logs.push("kube-apiserver", domain.LogRun, "last")
	f.logs.end("kube-apiserver", domain.LogRun)
	var texts []string
	for stream.Receive() {
		for _, l := range stream.Msg().GetLines() {
			texts = append(texts, l.GetText())
		}
	}
	if err := stream.Err(); err != nil {
		t.Errorf("stream ended with %v, want a clean end", err)
	}
	if len(texts) != 1 || texts[0] != "last" {
		t.Errorf("lines before the end = %q, want [last]", texts)
	}

	// 利用者が流れを閉じると、元の流れも閉じる。
	stream2, err := f.clusterClient().WatchLogs(ctx, connect.NewRequest(&uiv1.WatchLogsRequest{Component: "etcd", Kind: "run"}))
	if err != nil {
		t.Fatal(err)
	}
	if !stream2.Receive() {
		t.Fatalf("no first response: %v", stream2.Err())
	}
	cancel()
	deadline := time.Now().Add(5 * time.Second)
	for f.logs.opened("etcd", domain.LogRun) {
		if time.Now().After(deadline) {
			t.Fatal("the log source was not closed after the client went away")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestWatchLogsRejectsBadRequests(t *testing.T) {
	f := newFixture(t)
	for _, tc := range []struct {
		component, kind string
		want            connect.Code
	}{
		{"etcd", "stdout", connect.CodeInvalidArgument},
		{"etcd", "", connect.CodeInvalidArgument},
		{"kaidoku-unknown", "build", connect.CodeNotFound},
	} {
		stream, err := f.clusterClient().WatchLogs(t.Context(), connect.NewRequest(&uiv1.WatchLogsRequest{Component: tc.component, Kind: tc.kind}))
		if err == nil {
			for stream.Receive() {
			}
			err = stream.Err()
		}
		if connect.CodeOf(err) != tc.want {
			t.Errorf("WatchLogs(%s, %q): err = %v, want %v", tc.component, tc.kind, err, tc.want)
		}
	}
}

// 一度に多く出た行は、上限ごとにまとめて送る。
func TestWatchLogsBatchesLines(t *testing.T) {
	f := newFixture(t)
	texts := make([]string, 600)
	for i := range texts {
		texts[i] = fmt.Sprint(i)
	}
	f.logs.push("etcd", domain.LogBuild, texts...)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stream, err := f.clusterClient().WatchLogs(ctx, connect.NewRequest(&uiv1.WatchLogsRequest{Component: "etcd", Kind: "build"}))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for len(got) < len(texts) {
		if !stream.Receive() {
			t.Fatalf("stream ended: %v", stream.Err())
		}
		lines := stream.Msg().GetLines()
		if len(lines) > 256 {
			t.Fatalf("a response carried %d lines, want at most 256", len(lines))
		}
		for _, l := range lines {
			got = append(got, l.GetText())
		}
	}
	if strings.Join(got, ",") != strings.Join(texts, ",") {
		t.Errorf("lines are out of order")
	}
}

func TestNewRequiresLogs(t *testing.T) {
	events := eventrpc.New(eventrpc.Config{})
	_, err := httpapi.New(httpapi.Config{Cluster: newStub(), Components: failingCatalog{}, Settings: &stubSettings{}, Objects: objecttypesourcefake.New(), Submitter: objectsubmitterfake.New(), Traces: tracestorefake.New(), Events: events, Publisher: events, UI: fstest.MapFS{}, Port: port, Context: t.Context()})
	if err == nil || !strings.Contains(err.Error(), "Logs") {
		t.Errorf("err = %v, want Logs is required", err)
	}
}
