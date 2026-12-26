package usecase

import (
	"errors"
	"reflect"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 追跡は、定義のある対象にだけアタッチする。接続の観測は、定義がなくても、あとで起動するものも、コンポーネントごとに1つアタッチする。
func TestPlanRecording(t *testing.T) {
	target := func(c domain.ComponentName, pid int) Target {
		return Target{Process: domain.Process{Component: c, PID: pid}}
	}
	probes := func(ids ...domain.ProbeID) domain.FittedProbes {
		var f domain.FittedProbes
		for _, id := range ids {
			f.Probes = append(f.Probes, domain.Probe{ID: id, StepKind: "kind-" + string(id)})
		}
		return f
	}
	missing := domain.FittedProbes{Missing: []domain.MissingValue{{Probe: "gone", Name: "key"}}}
	kcm1, kcm2, sched, proxy := target("kcm", 1), target("kcm", 2), target("sched", 3), target("proxy", 0)

	targets := []Target{kcm1, sched, kcm2}
	fitted := []domain.FittedProbes{probes("a", "b"), missing, probes("a", "b")}
	got, err := planRecording(targets, append(targets, proxy), fitted)
	if err != nil {
		t.Fatal(err)
	}
	want := recordPlan{
		traced:     []Target{kcm1, kcm2},
		fitted:     map[domain.ComponentName]domain.FittedProbes{"kcm": probes("a", "b"), "sched": missing},
		roles:      map[probeRef]probeRole{{"kcm", "a"}: {kind: "kind-a"}, {"kcm", "b"}: {kind: "kind-b"}},
		components: []domain.ComponentName{"kcm", "sched", "proxy"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}

	if _, err := planRecording([]Target{sched}, []Target{sched, kcm1}, []domain.FittedProbes{missing}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("without probes: got %v, want ErrInvalidArgument", err)
	}
}
