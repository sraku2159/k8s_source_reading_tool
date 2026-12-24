package domain_test

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestTraceInFlowOrder(t *testing.T) {
	at := func(ms int) time.Time { return time.Date(2026, 12, 24, 0, 0, 0, ms*int(time.Millisecond), time.UTC) }
	api := func(id domain.StepID, when time.Time) domain.Step {
		return domain.Step{ID: id, Component: "kube-apiserver", Time: when}
	}
	etcd := func(id domain.StepID, when time.Time) domain.Step {
		return domain.Step{ID: id, Component: "etcd", Time: when}
	}
	link := func(from, to domain.StepID) domain.Link { return domain.Link{From: from, To: to} }
	// kube-apiserver の書き込みは戻りで観測するので、etcd の処理と変更の通知の受け取り（event）より時刻が後になる。
	writeSteps := []domain.Step{
		api("event", at(5)), api("write", at(6)), etcd("receive", at(1)), etcd("put", at(2)), etcd("done", at(3)), etcd("notify", at(4)),
	}
	writeLinks := []domain.Link{
		link("write", "done"), link("write", "put"), link("put", "notify"), link("notify", "event"), link("receive", "done"),
	}
	for name, c := range map[string]struct {
		steps   []domain.Step
		links   []domain.Link
		startup []domain.ComponentName
		// recording は、まだ記録の途中（Result がない）か。
		recording bool
		want      []domain.StepID
	}{
		"no steps":                 {},
		"already in order":         {steps: []domain.Step{api("a", at(1)), api("b", at(2))}, want: []domain.StepID{"a", "b"}},
		"arrived late":             {steps: []domain.Step{api("a", at(3)), etcd("b", at(1)), etcd("c", at(2))}, want: []domain.StepID{"b", "c", "a"}},
		"same time":                {steps: []domain.Step{api("b", at(1)), api("a", at(1))}, want: []domain.StepID{"b", "a"}},
		"same time with a link":    {steps: []domain.Step{api("b", at(1)), api("a", at(1))}, links: []domain.Link{link("a", "b")}, want: []domain.StepID{"a", "b"}},
		"without a time":           {steps: []domain.Step{api("a", time.Time{}), api("b", at(3)), api("c", time.Time{}), api("d", at(1))}, want: []domain.StepID{"a", "d", "b", "c"}},
		"observed at the return":   {steps: writeSteps, links: writeLinks, want: []domain.StepID{"write", "receive", "put", "done", "notify", "event"}},
		"while recording":          {steps: writeSteps, recording: true, want: []domain.StepID{"receive", "put", "done", "notify", "event", "write"}},
		"the record of a startup":  {steps: writeSteps, links: writeLinks, startup: []domain.ComponentName{"etcd"}, want: []domain.StepID{"receive", "put", "done", "notify", "event", "write"}},
		"links in a circle":        {steps: []domain.Step{api("a", at(1)), api("b", at(2))}, links: []domain.Link{link("a", "b"), link("b", "a")}, want: []domain.StepID{"a", "b"}},
		"a link to a missing step": {steps: []domain.Step{api("a", at(2)), api("b", at(1))}, links: []domain.Link{link("a", "gone")}, want: []domain.StepID{"b", "a"}},
		"a step before the cause of its cause": {
			steps: []domain.Step{api("c", at(1)), api("b", at(5)), etcd("a", at(9)), etcd("x", at(3))},
			links: []domain.Link{link("a", "b"), link("b", "c")},
			want:  []domain.StepID{"a", "b", "c", "x"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			before := slices.Clone(c.steps)
			tr := domain.Trace{Header: domain.TraceHeader{Startup: c.startup}, Steps: c.steps, Result: &domain.TraceResult{Links: c.links}}
			if c.recording {
				tr.Result = nil
			}
			var got []domain.StepID
			for _, s := range tr.InFlowOrder().Steps {
				got = append(got, s.ID)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
			if !reflect.DeepEqual(c.steps, before) {
				t.Error("InFlowOrder changed its receiver")
			}
		})
	}
}
