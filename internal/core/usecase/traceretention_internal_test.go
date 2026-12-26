package usecase

import (
	"maps"
	"reflect"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func retentionDay(d float64) time.Time {
	return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(d * float64(24*time.Hour)))
}

func edited(commit string, edit domain.EditVersionID) (string, map[domain.ComponentName]domain.EditVersionID) {
	if edit == "" {
		return commit, nil
	}
	return commit, map[domain.ComponentName]domain.EditVersionID{"kube-scheduler": edit}
}

func summary(id domain.TraceID, day float64, commit string, edit domain.EditVersionID) domain.TraceSummary {
	c, e := edited(commit, edit)
	return domain.TraceSummary{ID: id, Commit: c, Edits: e, StartedAt: retentionDay(day), Finished: true}
}

// バージョンが使われなくなった時刻は、そのバージョンで最後に記録したトレースの次に、別のバージョンで記録を始めた時刻。前のバージョンに戻して記録すると、
// 戻したバージョンはそこまで使っていたことになる。一番新しいトレースのバージョンと、今動いているバージョンは消さない。ゴールに結んだものは残す。
func TestPlanTraceRetention(t *testing.T) {
	const week = 7 * 24 * time.Hour
	// 新しいものから並ぶ（port.TraceStore.List の順）。v1 → v2 → v1 に戻す → 書き換えなし。
	traces := []domain.TraceSummary{
		summary("t5", 4, "aaa", ""),
		summary("t4", 3, "aaa", "v1"),
		summary("t3", 2, "aaa", "v1"),
		summary("t2", 1, "aaa", "v2"),
		summary("t1", 0, "aaa", "v1"),
	}
	ret := func(id domain.TraceID, day float64) TraceExpiry {
		return TraceExpiry{Trace: id, RetiredAt: retentionDay(day), ExpiresAt: retentionDay(day).Add(week)}
	}
	cases := []struct {
		name    string
		traces  []domain.TraceSummary
		linked  map[domain.TraceID]bool
		running *TraceVersion
		now     time.Time
		want    RetentionPlan
	}{
		{
			name: "before any expiry",
			now:  retentionDay(5),
			want: RetentionPlan{Pending: []TraceExpiry{ret("t4", 4), ret("t3", 4), ret("t2", 2), ret("t1", 4)}},
		},
		{
			name: "v2 expired, v1 not yet",
			now:  retentionDay(9.5),
			want: RetentionPlan{Expired: []TraceExpiry{ret("t2", 2)}, Pending: []TraceExpiry{ret("t4", 4), ret("t3", 4), ret("t1", 4)}},
		},
		{
			name: "exactly at expiry",
			now:  retentionDay(11),
			want: RetentionPlan{Expired: []TraceExpiry{ret("t4", 4), ret("t3", 4), ret("t2", 2), ret("t1", 4)}},
		},
		{
			name:   "linked traces are kept",
			linked: map[domain.TraceID]bool{"t1": true, "t5": true},
			now:    retentionDay(30),
			want:   RetentionPlan{Expired: []TraceExpiry{ret("t4", 4), ret("t3", 4), ret("t2", 2)}, Kept: []TraceExpiry{ret("t1", 4)}},
		},
		{
			name:    "the running version is in use",
			running: &TraceVersion{Commit: "aaa", Edits: map[domain.ComponentName]domain.EditVersionID{"kube-scheduler": "v1"}},
			now:     retentionDay(30),
			want:    RetentionPlan{Expired: []TraceExpiry{ret("t2", 2)}, Running: []TraceExpiry{ret("t4", 4), ret("t3", 4), ret("t1", 4)}},
		},
		{
			name: "another commit is another version",
			traces: []domain.TraceSummary{
				summary("b2", 1, "bbb", ""),
				summary("a1", 0, "aaa", ""),
			},
			now:  retentionDay(30),
			want: RetentionPlan{Expired: []TraceExpiry{ret("a1", 1)}},
		},
		{
			name: "an empty edits map is no edit",
			traces: []domain.TraceSummary{
				{ID: "e2", Commit: "aaa", Edits: map[domain.ComponentName]domain.EditVersionID{}, StartedAt: retentionDay(1)},
				summary("e1", 0, "aaa", ""),
			},
			now:  retentionDay(30),
			want: RetentionPlan{},
		},
		{
			name: "another combination of commits is another version",
			traces: []domain.TraceSummary{
				withCommits(summary("m2", 1, "aaa", ""), map[domain.ComponentName]string{"etcd": "eee", "kube-apiserver": "aaa", "kube-scheduler": "old"}),
				withCommits(summary("m1", 0, "aaa", ""), map[domain.ComponentName]string{"etcd": "eee", "kube-apiserver": "aaa", "kube-scheduler": "aaa"}),
			},
			now:  retentionDay(30),
			want: RetentionPlan{Expired: []TraceExpiry{ret("m1", 1)}},
		},
		{
			name: "traces without the commits of components compare the representative commit",
			traces: []domain.TraceSummary{
				withCommits(summary("m2", 2, "aaa", ""), map[domain.ComponentName]string{"kube-apiserver": "aaa", "kube-scheduler": "old"}),
				summary("m1", 1, "aaa", ""),
				summary("m0", 0, "bbb", ""),
			},
			now:  retentionDay(30),
			want: RetentionPlan{Expired: []TraceExpiry{ret("m0", 1)}},
		},
		{name: "no traces", traces: []domain.TraceSummary{}, now: retentionDay(30), want: RetentionPlan{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := c.traces
			if in == nil {
				in = traces
			}
			before := cloneSummaries(in)
			got := PlanTraceRetention(in, c.linked, c.running, week, c.now)
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("PlanTraceRetention =\n%+v\nwant\n%+v", got, c.want)
			}
			if !reflect.DeepEqual(in, before) {
				t.Errorf("PlanTraceRetention changed its input")
			}
		})
	}
}

func withCommits(s domain.TraceSummary, commits map[domain.ComponentName]string) domain.TraceSummary {
	s.Commits = commits
	return s
}

// 記録しなかったコンポーネントがあって代表のコミットが変わっても、どちらにもあるコンポーネントのコミットが同じなら同じバージョン。
func TestTraceVersionIgnoresComponentsOnOneSide(t *testing.T) {
	all := TraceVersion{Commit: "aaa", Commits: map[domain.ComponentName]string{"kube-apiserver": "aaa", "kube-proxy": "aaa", "kube-scheduler": "old"}}
	for _, c := range []struct {
		name  string
		other TraceVersion
		want  bool
	}{
		{"a component is missing", TraceVersion{Commit: "old", Commits: map[domain.ComponentName]string{"kube-scheduler": "old"}}, true},
		{"a shared component differs", TraceVersion{Commit: "aaa", Commits: map[domain.ComponentName]string{"kube-scheduler": "aaa"}}, false},
		{"no shared component, same commit", TraceVersion{Commit: "aaa", Commits: map[domain.ComponentName]string{"etcd": "eee"}}, true},
		{"no shared component, another commit", TraceVersion{Commit: "bbb"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := all.Equal(c.other); got != c.want {
				t.Errorf("Equal = %v, want %v", got, c.want)
			}
			if got := c.other.Equal(all); got != c.want {
				t.Errorf("Equal in reverse = %v, want %v", got, c.want)
			}
		})
	}
}

func cloneSummaries(in []domain.TraceSummary) []domain.TraceSummary {
	out := make([]domain.TraceSummary, len(in))
	for i, s := range in {
		out[i] = s
		out[i].Edits = maps.Clone(s.Edits)
	}
	return out
}
