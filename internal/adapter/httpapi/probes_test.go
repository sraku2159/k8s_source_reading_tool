package httpapi_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	probecatalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	tracev1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/trace/v1"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

const kcm = "kube-controller-manager"

func (f *fixture) probeClient() uiv1connect.ProbeServiceClient {
	return uiv1connect.NewProbeServiceClient(f.httpClient(), f.srv.URL+httpapi.APIPrefix)
}

// stubReloader は、記録の途中のトレースへの反映（usecase.ProbeReloader）のフェイク。err を返し、呼ばれた回数を数える。
type stubReloader struct {
	err   error
	calls int
}

func (r *stubReloader) ReloadProbes(context.Context) error {
	r.calls++
	return r.err
}

var builtinSync = domain.Probe{
	ID: "kcm-deployment-sync", Component: kcm, Function: syncDeployment, StepKind: "controller-sync", Detail: domain.DetailStep,
	Description: "Deployment を同期する。", Extract: []domain.Extraction{{Name: "key", Expr: "key"}},
}

// probeFixture は、組み込みの定義 builtinSync を持つ ProbeEditor と、kcm をビルド済みにしたクラスタを持つ fixture を返す。
func probeFixture(t *testing.T, reloader *stubReloader) uiv1connect.ProbeServiceClient {
	t.Helper()
	editor, err := usecase.NewProbeEditor(usecase.NewProbeOverrides(probecatalogfake.New(builtinSync)), reloader)
	if err != nil {
		t.Fatal(err)
	}
	f := newFixtureWith(t, nil, func(c *httpapi.Config) { c.Recording.Probes = editor })
	f.cluster.sources = []usecase.ComponentSource{{
		Component: kcm,
		Source:    domain.PreparedSource{Build: domain.BuildSource{Resolved: domain.ResolvedSource{Commit: strings.Repeat("a", 40)}}},
	}}
	return f.probeClient()
}

// 足す（行の定義）、組み込みを外す、戻す、足した定義を外す、が一覧に出て、そのたびに記録の途中へ反映する。
func TestProbeService(t *testing.T) {
	reloader := &stubReloader{}
	client := probeFixture(t, reloader)
	ctx := t.Context()
	list := func() []*uiv1.ListedProbe {
		t.Helper()
		res, err := client.ListProbes(ctx, connect.NewRequest(&uiv1.ListProbesRequest{Component: kcm}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.GetProbes()
	}
	builtin := &uiv1.ListedProbe{Definition: &uiv1.ProbeDefinition{
		Id: "kcm-deployment-sync", Component: kcm, Function: syncDeployment, StepKind: "controller-sync",
		Description: "Deployment を同期する。", Extract: []*uiv1.ProbeExtraction{{Name: "key", Expr: "key"}},
	}}
	if got := list(); len(got) != 1 || !proto.Equal(got[0], builtin) {
		t.Fatalf("initial list = %v, want [%v]", got, builtin)
	}

	added := &uiv1.ProbeDefinition{
		Id: "my-line", Component: kcm, Function: syncDeployment, File: "pkg/controller/deployment/sync.go", Line: 42,
		Condition: `key != ""`, Extract: []*uiv1.ProbeExtraction{{Name: "key", Expr: "key"}}, StepKind: "controller-sync",
	}
	res, err := client.SetProbe(ctx, connect.NewRequest(&uiv1.SetProbeRequest{Definition: added}))
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Msg.GetChange().GetNotApplied(); got != "" {
		t.Errorf("SetProbe not_applied = %q, want empty", got)
	}
	if _, err := client.RemoveProbe(ctx, connect.NewRequest(&uiv1.RemoveProbeRequest{Component: kcm, Id: "kcm-deployment-sync"})); err != nil {
		t.Fatal(err)
	}
	removedBuiltin := proto.Clone(builtin).(*uiv1.ListedProbe)
	removedBuiltin.Removed = true
	want := []*uiv1.ListedProbe{removedBuiltin, {Definition: added, Added: true}}
	if got := list(); len(got) != 2 || !proto.Equal(got[0], want[0]) || !proto.Equal(got[1], want[1]) {
		t.Errorf("list after set and remove = %v, want %v", got, want)
	}

	if _, err := client.RestoreProbe(ctx, connect.NewRequest(&uiv1.RestoreProbeRequest{Component: kcm, Id: "kcm-deployment-sync"})); err != nil {
		t.Fatal(err)
	}
	if _, err := client.RemoveProbe(ctx, connect.NewRequest(&uiv1.RemoveProbeRequest{Component: kcm, Id: "my-line"})); err != nil {
		t.Fatal(err)
	}
	if got := list(); len(got) != 1 || !proto.Equal(got[0], builtin) {
		t.Errorf("list after restore and removing the added one = %v, want [%v]", got, builtin)
	}
	if reloader.calls != 4 {
		t.Errorf("reloads = %d, want 4 (one per change)", reloader.calls)
	}
}

// 記録の途中への反映に失敗しても、変更は持ったまま成功で返し、not_applied に理由を入れる。
func TestProbeServiceNotApplied(t *testing.T) {
	client := probeFixture(t, &stubReloader{err: errors.New("agent unreachable")})
	ctx := t.Context()
	res, err := client.RemoveProbe(ctx, connect.NewRequest(&uiv1.RemoveProbeRequest{Component: kcm, Id: "kcm-deployment-sync"}))
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Msg.GetChange().GetNotApplied(); !strings.Contains(got, "agent unreachable") {
		t.Errorf("not_applied = %q, want the reload error", got)
	}
	if !res.Msg.GetChange().GetOtherFailure() {
		t.Error("other_failure = false, want true for a failure that is not about a probe")
	}
	list, err := client.ListProbes(ctx, connect.NewRequest(&uiv1.ListProbesRequest{Component: kcm}))
	if err != nil {
		t.Fatal(err)
	}
	if got := list.Msg.GetProbes(); len(got) != 1 || !got[0].GetRemoved() {
		t.Errorf("list = %v, want the builtin probe removed", got)
	}
}

// 新しく観測しなくなった定義と取り出さなくなった値は、元のエラーの文とは別に、画面で文にできる形で返す。
func TestProbeServiceTellsUnobservedProbes(t *testing.T) {
	notObserved := &usecase.NotObservedError{
		Unplaced: []domain.UnplacedProbe{{
			Probe: domain.Probe{ID: "mine", Component: kcm, Function: syncDeployment}, Point: domain.ProbeEntry,
			Reason: domain.UnplacedRejected, Detail: "no variable kye", Cause: domain.RejectVariableMissing, Variables: []string{"kye"},
		}},
		Missing: []domain.MissingValue{{Probe: "mine", Name: "parent", Expr: "runtime.curg.parentGoid", Fact: "dwarf-field:runtime.g#parentGoid"}},
	}
	reloader := &stubReloader{err: notObserved}
	client := probeFixture(t, reloader)
	set := func() *uiv1.ProbeChange {
		t.Helper()
		res, err := client.SetProbe(t.Context(), connect.NewRequest(&uiv1.SetProbeRequest{
			Definition: &uiv1.ProbeDefinition{Id: "mine", Component: kcm, Function: syncDeployment, StepKind: "s"},
		}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.GetChange()
	}
	change := set()
	want := &tracev1.UnplacedProbe{
		Id: "mine", Function: syncDeployment, Point: "entry", Reason: "rejected", Detail: "no variable kye", Cause: "variable-missing", Variables: []string{"kye"},
	}
	if got := change.GetUnplaced(); len(got) != 1 || !proto.Equal(got[0], want) {
		t.Errorf("unplaced = %v, want [%v]", got, want)
	}
	if got := change.GetMissingValues(); len(got) != 1 || got[0].GetProbeId() != "mine" || got[0].GetName() != "parent" {
		t.Errorf("missing_values = %v, want the parent of mine", got)
	}
	if change.GetNotApplied() == "" || change.GetOtherFailure() {
		t.Errorf("change = %v, want the original error and no other failure", change)
	}
	reloader.err = &usecase.NotObservedError{Unplaced: notObserved.Unplaced, Other: errors.New("agent unreachable")}
	if change := set(); !change.GetOtherFailure() || !strings.Contains(change.GetNotApplied(), "agent unreachable") {
		t.Errorf("change = %v, want the other failure told as well", change)
	}
}

// 正しくない定義、まだビルドしていないコンポーネント、外していない定義を戻す、操作が組み立てられていないときのそれぞれの応答。
func TestProbeServiceErrors(t *testing.T) {
	client := probeFixture(t, &stubReloader{})
	unset := newFixtureWith(t, nil).probeClient()
	ctx := t.Context()
	setReq := func(d *uiv1.ProbeDefinition) *connect.Request[uiv1.SetProbeRequest] {
		return connect.NewRequest(&uiv1.SetProbeRequest{Definition: d})
	}
	valid := &uiv1.ProbeDefinition{Id: "p", Component: kcm, Function: syncDeployment, StepKind: "s"}
	cases := []struct {
		name string
		do   func() error
		want connect.Code
	}{
		{"no definition", func() error { _, err := client.SetProbe(ctx, setReq(nil)); return err }, connect.CodeInvalidArgument},
		{"symbol with a space", func() error {
			d := proto.Clone(valid).(*uiv1.ProbeDefinition)
			d.Function = "pkg.Func extra"
			_, err := client.SetProbe(ctx, setReq(d))
			return err
		}, connect.CodeInvalidArgument},
		{"line and return together", func() error {
			d := proto.Clone(valid).(*uiv1.ProbeDefinition)
			d.File, d.Line, d.Return = "a.go", 3, true
			_, err := client.SetProbe(ctx, setReq(d))
			return err
		}, connect.CodeInvalidArgument},
		{"negative line", func() error {
			d := proto.Clone(valid).(*uiv1.ProbeDefinition)
			d.File, d.Line = "a.go", -1
			_, err := client.SetProbe(ctx, setReq(d))
			return err
		}, connect.CodeInvalidArgument},
		{"component not built", func() error {
			d := proto.Clone(valid).(*uiv1.ProbeDefinition)
			d.Component = "kube-scheduler"
			_, err := client.SetProbe(ctx, setReq(d))
			return err
		}, connect.CodeFailedPrecondition},
		{"list without a component", func() error {
			_, err := client.ListProbes(ctx, connect.NewRequest(&uiv1.ListProbesRequest{}))
			return err
		}, connect.CodeInvalidArgument},
		{"restore what is not removed", func() error {
			_, err := client.RestoreProbe(ctx, connect.NewRequest(&uiv1.RestoreProbeRequest{Component: kcm, Id: "kcm-deployment-sync"}))
			return err
		}, connect.CodeNotFound},
		{"not configured", func() error {
			_, err := unset.ListProbes(ctx, connect.NewRequest(&uiv1.ListProbesRequest{Component: kcm}))
			return err
		}, connect.CodeFailedPrecondition},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := connect.CodeOf(c.do()); got != c.want {
				t.Errorf("code = %v, want %v", got, c.want)
			}
		})
	}
}
