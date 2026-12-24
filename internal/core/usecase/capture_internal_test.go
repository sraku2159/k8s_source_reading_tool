package usecase

import (
	"reflect"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 残りは、コンポーネントごとに残しているスナップショット（残したバイナリは、同じビルドなら1回）を引き、そのコンポーネントの取り付けの数で割る。
func TestCaptureBudgets(t *testing.T) {
	fn := []domain.DetailedFunction{{Component: "a", Function: "p.f"}}
	targets := []captureTarget{
		{process: domain.Process{Component: "a", PID: 1}, functions: fn},
		{process: domain.Process{Component: "a", PID: 2}, functions: fn},
		{process: domain.Process{Component: "b", PID: 3}, functions: fn},
	}
	stored := []domain.Capture{
		{Component: "a", DiskUsage: 10, Binary: "1:1", BinaryDiskUsage: 20}, {Component: "a", DiskUsage: 10, Binary: "1:1", BinaryDiskUsage: 20},
		{Component: "b", DiskUsage: 120}, {Component: "c", DiskUsage: 7},
	}
	got := captureBudgets(targets, stored, 100)
	want := map[domain.ComponentName]int64{"a": 30, "b": -20}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("budgets = %v, want %v", got, want)
	}
}

// 詳しく記録する関数があるプロセスだけを選び、そのコンポーネントの関数だけを持たせる。
func TestCaptureTargets(t *testing.T) {
	a, b := domain.Process{Component: "a", PID: 1}, domain.Process{Component: "b", PID: 2}
	fns := []domain.DetailedFunction{{Component: "a", Function: "p.f"}, {Component: "c", Function: "p.g"}, {Component: "a", Function: "p.h"}}
	got := captureTargets([]Target{{Process: a}, {Process: b}}, fns)
	want := []captureTarget{{process: a, functions: []domain.DetailedFunction{fns[0], fns[2]}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("targets = %+v, want %+v", got, want)
	}
	plan := capturePlan(want[0].functions, 5)
	if err := plan.Validate(); err != nil || plan.MaxBytes != 5 || plan.Targets[0].Limit != domain.DefaultCaptureLimit || plan.Targets[1].Function != "p.h" {
		t.Errorf("plan = %+v (%v)", plan, err)
	}
}

// マークを時刻の順に並べ、ステップと結びつける。引数は変えない。goroutine の分からないマークは結びつけない。
func TestLinkCaptureMarks(t *testing.T) {
	t0 := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	steps := []domain.Step{
		{ID: "s1", Component: "a", Function: "p.f", Goroutine: 7, Time: t0},
		{ID: "s2", Component: "a", Function: "p.f", Goroutine: 7, Time: t0.Add(time.Second)},
	}
	marks := []domain.CaptureMark{
		{Capture: "c2", Component: "a", Function: "p.f", Goroutine: 7, At: t0.Add(time.Second + time.Millisecond)},
		{Capture: "c1", Component: "a", Function: "p.f", Goroutine: 7, At: t0.Add(2 * time.Millisecond)},
	}
	skips := []domain.CaptureSkipMark{
		{Component: "a", Function: "p.f", At: t0},
		{Component: "a", Function: "p.f", Goroutine: 7, At: t0.Add(time.Second)},
	}
	gotMarks, gotSkips := linkCaptureMarks(marks, skips, steps)
	if gotMarks[0].Capture != "c1" || gotMarks[0].Step != "s1" || gotMarks[1].Step != "s2" {
		t.Errorf("marks = %+v", gotMarks)
	}
	if gotSkips[0].Step != "" || gotSkips[1].Step != "s2" {
		t.Errorf("skips = %+v", gotSkips)
	}
	if marks[0].Step != "" || skips[1].Step != "" {
		t.Error("inputs were changed")
	}
}
