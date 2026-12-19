package usecase

import (
	"reflect"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestNarrow(t *testing.T) {
	web := domain.SubmittedObject{Namespace: "default", Name: "web"}
	key := domain.CorrelationKey{Kind: domain.KeyWorkqueueKey, Value: "x"}
	link := func(from, to domain.StepID) domain.Link {
		return domain.Link{From: from, To: to, Basis: []domain.CorrelationKey{key}}
	}
	ref := func(ns, name string) domain.ObjectRef { return domain.ObjectRef{Namespace: ns, Name: name} }
	type step struct {
		id      domain.StepID
		lost    int
		objects []domain.ObjectRef
		access  bool // Service へのアクセス（オブジェクトを指さない）
	}
	cases := []struct {
		name             string
		object           domain.SubmittedObject
		steps            []step
		result           domain.TraceResult
		wantUncorrelated []domain.StepID
		wantUnrelated    []domain.StepID
	}{
		{
			name:   "lease renewal is unrelated",
			object: web,
			steps: []step{
				{id: "add", objects: []domain.ObjectRef{ref("default", "web")}},
				{id: "sync"},
				{id: "lease"},
			},
			result:        domain.TraceResult{Links: []domain.Link{link("add", "sync")}, Uncorrelated: []domain.StepID{"lease"}},
			wantUnrelated: []domain.StepID{"lease"},
		},
		{
			name:   "a cut chain of child objects stays uncorrelated",
			object: web,
			steps: []step{
				{id: "add", objects: []domain.ObjectRef{ref("default", "web")}},
				// ReplicaSet の作成の観測を外したので、ReplicaSet の sync と Pod の作成が起点からたどれない。
				{id: "rs-sync", objects: []domain.ObjectRef{{Namespace: "default", Name: "web-7c9f", UID: "u-rs"}}},
				{id: "pod-create", objects: []domain.ObjectRef{{Namespace: "default", Name: "p1", OwnerUID: "u-rs"}}},
				{id: "other", objects: []domain.ObjectRef{ref("default", "web2")}},
				{id: "other-ns", objects: []domain.ObjectRef{ref("kube-system", "web-1")}},
			},
			result: domain.TraceResult{
				Links:        []domain.Link{link("rs-sync", "pod-create")},
				Uncorrelated: []domain.StepID{"add", "other", "other-ns"},
			},
			wantUncorrelated: []domain.StepID{"add", "rs-sync", "pod-create"},
			wantUnrelated:    []domain.StepID{"other", "other-ns"},
		},
		{
			name:   "objects of reached steps are related",
			object: web,
			steps: []step{
				{id: "add", objects: []domain.ObjectRef{ref("default", "web")}},
				{id: "write", objects: []domain.ObjectRef{{UID: "u-web"}}},
				{id: "rs-create", objects: []domain.ObjectRef{{Namespace: "default", Name: "rs", OwnerUID: "u-web"}}},
			},
			result: domain.TraceResult{
				Merges:       []domain.MergeGroup{{Steps: []domain.StepID{"add", "write"}, Key: key}},
				Uncorrelated: []domain.StepID{"rs-create"},
			},
			wantUncorrelated: []domain.StepID{"rs-create"},
		},
		{
			name:   "lost steps stay uncorrelated",
			object: web,
			steps: []step{
				{id: "add", objects: []domain.ObjectRef{ref("default", "web")}},
				{id: "lost", lost: 2},
			},
			result:           domain.TraceResult{Uncorrelated: []domain.StepID{"add", "lost"}},
			wantUncorrelated: []domain.StepID{"add", "lost"},
		},
		{
			name:   "no step names the object",
			object: web,
			steps: []step{
				{id: "sync", objects: []domain.ObjectRef{ref("default", "web-7c9f")}},
				{id: "lease"},
			},
			result:           domain.TraceResult{Uncorrelated: []domain.StepID{"sync", "lease"}},
			wantUncorrelated: []domain.StepID{"sync"},
			wantUnrelated:    []domain.StepID{"lease"},
		},
		{
			// 0030: 関係する Pod（持ち主が関係する ReplicaSet）の status の更新につながったアクセスは、関係する。
			// 関係しないステップ（kube-proxy の書き込み）につながっただけのアクセスと、つながらないアクセスは、関係しない。
			name:   "an access linked to a related pod is related",
			object: web,
			steps: []step{
				{id: "add", objects: []domain.ObjectRef{ref("default", "web")}},
				{id: "rs-sync", objects: []domain.ObjectRef{{Namespace: "default", Name: "web-7c9f", UID: "u-rs"}}},
				{id: "pod-status", objects: []domain.ObjectRef{{Namespace: "default", Name: "web-7c9f-a", OwnerUID: "u-rs"}}},
				{id: "proxy-write"},
				{id: "access", access: true},
				{id: "other-status", objects: []domain.ObjectRef{ref("default", "db-0")}},
				{id: "other-access", access: true},
				{id: "lonely-access", access: true},
			},
			result: domain.TraceResult{
				Links: []domain.Link{
					link("add", "rs-sync"), link("pod-status", "access"), link("proxy-write", "access"),
					link("other-status", "other-access"),
				},
				Uncorrelated: []domain.StepID{"lonely-access"},
			},
			wantUncorrelated: []domain.StepID{"pod-status"},
			wantUnrelated:    []domain.StepID{"proxy-write", "other-status", "other-access", "lonely-access"},
		},
		{
			// 0030: Pod の status の更新が、その Pod の bind に関連付けでつながれば（ルール pod-bound-status）、たどれた
			// ステップになり、「関連付けられなかった処理」には入らない。つながったアクセスも、たどれたものになる。
			name:   "a pod status linked to its bind is correlated",
			object: web,
			steps: []step{
				{id: "add", objects: []domain.ObjectRef{ref("default", "web")}},
				{id: "bind", objects: []domain.ObjectRef{{Namespace: "default", Name: "web-7c9f-a", UID: "u-pod"}}},
				{id: "pod-status", objects: []domain.ObjectRef{{Namespace: "default", Name: "web-7c9f-a", UID: "u-pod", OwnerUID: "u-rs"}}},
				{id: "access", access: true},
			},
			result: domain.TraceResult{
				Links: []domain.Link{link("add", "bind"), link("bind", "pod-status"), link("pod-status", "access")},
			},
		},
		{
			name:             "no submitted object narrows nothing",
			steps:            []step{{id: "add", objects: []domain.ObjectRef{ref("default", "web")}}, {id: "lease"}},
			result:           domain.TraceResult{Uncorrelated: []domain.StepID{"add", "lease"}},
			wantUncorrelated: []domain.StepID{"add", "lease"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var lost, access []bool
			var ids []domain.StepID
			var objects [][]domain.ObjectRef
			var steps []domain.Step
			var accesses []domain.TraceAccess
			for _, s := range c.steps {
				lost = append(lost, s.lost > 0)
				access = append(access, s.access)
				ids = append(ids, s.id)
				objects = append(objects, s.objects)
				if s.access {
					accesses = append(accesses, domain.TraceAccess{ID: s.id})
				} else {
					steps = append(steps, domain.Step{ID: s.id, Lost: s.lost})
				}
			}
			got := narrow(c.object, lost, access, ids, objects, c.result)
			if !reflect.DeepEqual(got.Uncorrelated, c.wantUncorrelated) || !reflect.DeepEqual(got.Unrelated, c.wantUnrelated) {
				t.Errorf("narrow = uncorrelated %v, unrelated %v; want %v, %v", got.Uncorrelated, got.Unrelated, c.wantUncorrelated, c.wantUnrelated)
			}
			if !reflect.DeepEqual(got.Links, c.result.Links) || !reflect.DeepEqual(got.Merges, c.result.Merges) {
				t.Errorf("narrow changed links or merges: %+v", got)
			}
			if err := (domain.Trace{Steps: steps, Accesses: accesses, Result: &got}).Validate(); err != nil {
				t.Errorf("narrowed result is invalid: %v", err)
			}
		})
	}
}

func TestStartObject(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	at := func(sec int, probe domain.ProbeID) domain.Event {
		return domain.Event{Probe: probe, Time: t0.Add(time.Duration(sec) * time.Second)}
	}
	creations := map[domain.ProbeID]domain.ObjectRef{
		"create-web": {Namespace: "default", Name: "web"},
		"create-db":  {Namespace: "default", Name: "db"},
		"create-uid": {UID: "u1"},
	}
	created := func(e domain.Event) (domain.ObjectRef, bool) {
		o, ok := creations[e.Probe]
		return o, ok
	}
	web := domain.SubmittedObject{Namespace: "default", Name: "web"}
	db := domain.SubmittedObject{Namespace: "default", Name: "db"}
	cases := []struct {
		name   string
		object domain.SubmittedObject
		events []domain.Event
		want   domain.SubmittedObject
	}{
		{"submitted object wins", db, []domain.Event{at(1, "create-web")}, db},
		{"first created object", domain.SubmittedObject{}, []domain.Event{at(1, "lease"), at(2, "create-web"), at(3, "create-db")}, web},
		{"earliest time, not first in order", domain.SubmittedObject{}, []domain.Event{at(3, "create-db"), at(2, "create-web")}, web},
		{"same time keeps the earlier event", domain.SubmittedObject{}, []domain.Event{at(2, "create-db"), at(2, "create-web")}, db},
		{"object without a name is skipped", domain.SubmittedObject{}, []domain.Event{at(1, "create-uid"), at(2, "create-web")}, web},
		{"nothing created", domain.SubmittedObject{}, []domain.Event{at(1, "lease")}, domain.SubmittedObject{}},
		{"no events", domain.SubmittedObject{}, nil, domain.SubmittedObject{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := startObject(c.object, c.events, created); got != c.want {
				t.Errorf("startObject = %+v, want %+v", got, c.want)
			}
		})
	}
}
