package usecase

import (
	"reflect"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 選んだものだけを、ゴールに結んだもの（閉じたゴールを含む）、記録を終えて保存し終えていないもの、ゴールを読めずに確かめられないものを
// 残して消す。
func TestPlanTraceDeletion(t *testing.T) {
	recording := summary("recording", 4, "aaa", "")
	recording.Finished = false
	traces := []domain.TraceSummary{recording, summary("t3", 3, "aaa", ""), summary("t2", 2, "aaa", ""), summary("t1", 1, "aaa", "")}
	open := domain.Goal{ID: "g1", Title: "開いている", Traces: []domain.TraceID{"t2"}}
	closed := domain.Goal{ID: "g2", Title: "閉じた", Traces: []domain.TraceID{"t2", "recording"}, ClosedAt: retentionDay(3)}
	all := map[domain.TraceID]bool{"recording": true, "t3": true, "t2": true, "t1": true, "gone": true}
	for _, tt := range []struct {
		name     string
		goals    []domain.Goal
		complete bool
		selected map[domain.TraceID]bool
		want     TraceDeletionPlan
	}{
		{"nothing is selected", []domain.Goal{open}, true, nil, TraceDeletionPlan{}},
		{"only the selected ones", nil, true, map[domain.TraceID]bool{"t1": true}, TraceDeletionPlan{Delete: []domain.TraceID{"t1"}}},
		{
			"linked and unfinished", []domain.Goal{open}, true, all,
			TraceDeletionPlan{
				Delete: []domain.TraceID{"t3", "t1"},
				Keep:   []KeptTrace{{Trace: "recording", Reason: KeepUnfinished}, {Trace: "t2", Reason: KeepLinked, Goals: []domain.Goal{open}}},
			},
		},
		{
			"linked to several goals, one of them closed", []domain.Goal{open, closed}, true, all,
			TraceDeletionPlan{
				Delete: []domain.TraceID{"t3", "t1"},
				Keep: []KeptTrace{
					{Trace: "recording", Reason: KeepLinked, Goals: []domain.Goal{closed}},
					{Trace: "t2", Reason: KeepLinked, Goals: []domain.Goal{open, closed}},
				},
			},
		},
		{
			"a goal is unreadable", []domain.Goal{open}, false, all,
			TraceDeletionPlan{Keep: []KeptTrace{
				{Trace: "recording", Reason: KeepUnfinished}, {Trace: "t3", Reason: KeepUnknownLink},
				{Trace: "t2", Reason: KeepLinked, Goals: []domain.Goal{open}}, {Trace: "t1", Reason: KeepUnknownLink},
			}},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := PlanTraceDeletion(traces, tt.goals, tt.complete, tt.selected); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("PlanTraceDeletion = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// あるバージョンの一番新しいトレースを消すと、残ったトレースの期限が決まるか早まる。ほかのトレースを消しても変わらないか、延びる。
func TestSoonerExpiries(t *testing.T) {
	// 新しいものから並ぶ。v1 → v2 → v1 に戻す → v2 に戻す。
	traces := []domain.TraceSummary{summary("v2-new", 20, "aaa", "v2"), summary("v1-new", 10, "aaa", "v1"), summary("v2-old", 2, "aaa", "v2"), summary("v1-old", 1, "aaa", "v1")}
	expires := func(id domain.TraceID, retired float64) TraceExpiry {
		return TraceExpiry{Trace: id, RetiredAt: retentionDay(retired), ExpiresAt: retentionDay(retired).Add(DefaultTraceRetention)}
	}
	for _, tt := range []struct {
		name    string
		deleted domain.TraceID
		want    []TraceExpiry
	}{
		{"the newest of an old version", "v1-new", []TraceExpiry{expires("v1-old", 2)}},
		{"the newest of the version in use", "v2-new", []TraceExpiry{expires("v2-old", 10)}},
		{"an older one", "v1-old", nil},
		{"one that made another version old", "v2-old", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var rest []domain.TraceSummary
			for _, s := range traces {
				if s.ID != tt.deleted {
					rest = append(rest, s)
				}
			}
			plan := func(list []domain.TraceSummary) RetentionPlan {
				return PlanTraceRetention(list, nil, nil, DefaultTraceRetention, retentionDay(21))
			}
			if got := soonerExpiries(plan(traces), plan(rest)); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("soonerExpiries = %+v, want %+v", got, tt.want)
			}
		})
	}
}
