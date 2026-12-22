package httpapi_test

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"

	debuggerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/debugger/fake"
	publisherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/eventpublisher/fake"
	goalstorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/goalstore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	probefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// reloadNothing は、記録の途中への反映をしない usecase.ProbeReloader。
type reloadNothing struct{}

func (reloadNothing) ReloadProbes(context.Context) error { return nil }

// どのゴールにも残していない観測する箇所の変更があると、OpenGoal は外れる分を誤りの詳細に付けて failed_precondition を返し、
// discard_unsaved_probes なら外して開く（docs/decisions/0031-goal-store.md の「観測する箇所をゴールごとに持つ形」）。
func TestGoalServiceOpenGoalWithUnsavedProbes(t *testing.T) {
	kcm := domain.Process{Component: "kube-controller-manager", PID: 10}
	breakpoints, err := usecase.NewBreakpoints(usecase.BreakpointsConfig{
		Debugger: debuggerfake.New(kcm), Targets: targets{{Process: kcm}}, Events: publisherfake.New(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = breakpoints.Close(context.Background()) })
	goals, err := usecase.NewGoals(usecase.GoalsConfig{Store: goalstorefake.New()})
	if err != nil {
		t.Fatal(err)
	}
	builtin := domain.Probe{ID: "kcm-sync", Component: kcm.Component, Function: "f", Detail: domain.DetailStep, StepKind: "s"}
	editor, err := usecase.NewProbeEditor(usecase.NewProbeOverrides(probefake.New(builtin)), reloadNothing{})
	if err != nil {
		t.Fatal(err)
	}
	current, err := usecase.NewGoalBreakpoints(usecase.GoalBreakpointsConfig{Goals: goals, Breakpoints: breakpoints, Probes: editor})
	if err != nil {
		t.Fatal(err)
	}
	goalProbes, err := usecase.NewGoalProbeEditor(editor, current)
	if err != nil {
		t.Fatal(err)
	}
	f := newFixtureWith(t, nil, func(c *httpapi.Config) {
		c.Goals = goals
		c.Breakpoints = current
		c.CurrentGoal = current
	})
	client := f.goalClient()
	ctx := t.Context()

	created, err := client.CreateGoal(ctx, connect.NewRequest(&uiv1.CreateGoalRequest{Goal: &uiv1.Goal{Title: "t"}}))
	if err != nil {
		t.Fatal(err)
	}
	id := created.Msg.GetId()
	added := domain.Probe{
		ID: "kcm-process-next", Component: kcm.Component, Detail: domain.DetailStep, StepKind: "process-next",
		Function: "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).processNextWorkItem",
	}
	if err := goalProbes.Set(ctx, added, domain.BuildSource{}); err != nil {
		t.Fatal(err)
	}
	if err := goalProbes.Remove(ctx, kcm.Component, "kcm-sync", domain.BuildSource{}); err != nil {
		t.Fatal(err)
	}

	_, err = client.OpenGoal(ctx, connect.NewRequest(&uiv1.OpenGoalRequest{Id: id}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("OpenGoal with unsaved probes = %v, want failed_precondition", err)
	}
	var unsaved *uiv1.UnsavedProbes
	if ce := new(connect.Error); errors.As(err, &ce) {
		for _, d := range ce.Details() {
			if v, derr := d.Value(); derr == nil {
				if u, ok := v.(*uiv1.UnsavedProbes); ok {
					unsaved = u
				}
			}
		}
	}
	if unsaved == nil || len(unsaved.GetAdded()) != 1 || unsaved.GetAdded()[0].GetId() != string(added.ID) ||
		len(unsaved.GetRemoved()) != 1 || unsaved.GetRemoved()[0].GetId() != "kcm-sync" {
		t.Fatalf("UnsavedProbes detail = %v, want kcm-process-next added and kcm-sync removed", unsaved)
	}

	opened, err := client.OpenGoal(ctx, connect.NewRequest(&uiv1.OpenGoalRequest{Id: id, DiscardUnsavedProbes: true}))
	if err != nil {
		t.Fatalf("OpenGoal with discard_unsaved_probes = %v", err)
	}
	if opened.Msg.GetProbesNotApplied() != "" {
		t.Errorf("probes_not_applied = %q, want empty", opened.Msg.GetProbesNotApplied())
	}
	listed, err := goalProbes.List(ctx, kcm.Component, domain.BuildSource{})
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].Probe.ID != builtin.ID || listed[0].Removed {
		t.Errorf("probes after discarding = %+v, want only the builtin %s, not removed", listed, builtin.ID)
	}
}
