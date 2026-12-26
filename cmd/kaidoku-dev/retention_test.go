package main

import (
	"context"
	"log/slog"
	"reflect"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/goalstore/fake"
	tracestorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// 今動いているバージョンは、記録を始めたときにトレースに入るバージョンと同じ。クラスタを起動していなければ分からない。
func TestRunningVersion(t *testing.T) {
	if _, ok := runningVersion(nil); ok {
		t.Errorf("runningVersion(nil) is known, want unknown")
	}
	src := domain.ResolvedSource{Commit: "aaa"}
	got, ok := runningVersion([]usecase.Target{
		{Process: domain.Process{Component: "kube-scheduler"}, Source: src, Edit: "v1"},
		{Process: domain.Process{Component: "kube-apiserver"}, Source: src},
		{Process: domain.Process{Component: "kube-proxy"}, Source: domain.ResolvedSource{Commit: "bbb"}},
	})
	want := usecase.TraceVersion{
		Commit:  "aaa",
		Commits: map[domain.ComponentName]string{"kube-scheduler": "aaa", "kube-apiserver": "aaa", "kube-proxy": "bbb"},
		Edits:   map[domain.ComponentName]domain.EditVersionID{"kube-scheduler": "v1"},
	}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("runningVersion = %+v, %v, want %+v", got, ok, want)
	}
}

// 起動したときに1回消し、kick のたびにまた消す。ctx が終わると止まる。
func TestPrunePeriodically(t *testing.T) {
	traces := tracestorefake.New()
	day := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	create := func(at time.Time, edit domain.EditVersionID) domain.TraceID {
		h := domain.TraceHeader{StartedAt: at}
		if edit != "" {
			h.Edits = map[domain.ComponentName]domain.EditVersionID{"kube-scheduler": edit}
		}
		id, err := traces.Create(t.Context(), h)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	first := create(day, "v1")
	create(day.AddDate(0, 0, 1), "v2")
	goals, err := usecase.NewGoals(usecase.GoalsConfig{Store: fake.New()})
	if err != nil {
		t.Fatal(err)
	}
	r, err := usecase.NewTraceRetention(usecase.TraceRetentionConfig{Traces: traces, Goals: goals, Now: func() time.Time { return day.AddDate(0, 1, 0) }})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	kick, done := prunePeriodically(ctx, r, slog.New(slog.DiscardHandler))
	waitGone := func(id domain.TraceID) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			if _, err := traces.Get(t.Context(), id); err != nil {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("trace %s was not pruned", id)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	waitGone(first)
	create(day.AddDate(0, 0, 2), "v3") // v2 のトレースが古いバージョンになる
	list, err := traces.List(t.Context(), domain.TraceFilter{})
	if err != nil || len(list) != 2 {
		t.Fatalf("List = %v, %v", list, err)
	}
	kick()
	kick() // 重ねて呼んでも止まらない。
	waitGone(list[1].ID)
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("prunePeriodically did not stop")
	}
}
