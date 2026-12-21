package httpapi_test

import (
	"errors"
	"strings"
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
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	commonv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/common/v1"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

func ptr[V any](v V) *V { return &v }

// built は、name をビルド済みにする。
func (f *fixture) built(names ...domain.ComponentName) {
	for _, n := range names {
		f.cluster.sources = append(f.cluster.sources, usecase.ComponentSource{Component: n})
	}
}

func TestGetComponentSettings(t *testing.T) {
	f := newFixture(t)
	f.built("kube-apiserver")
	f.settings.report = usecase.ComponentSettingsReport{
		Flags: []usecase.FlagSetting{
			{Doc: domain.FlagDoc{Name: "v", Type: "Level", Default: "0", Description: "verbosity", Section: "Logs flags"}, Value: ptr("2"), Loaded: ptr("2")},
			{Doc: domain.FlagDoc{Name: "address", Type: "string", Default: "0.0.0.0"}},
		},
		FeatureGates: []usecase.FeatureGateSetting{
			{Gate: domain.FeatureGate{Name: "AGate", Default: true, Stage: domain.StageBeta, LockToDefault: true,
				KEP:        &domain.KEP{Number: 1234, Title: "A", URL: "https://example.invalid/kep"},
				Definition: domain.Position{File: "pkg/features/kube_features.go", Line: 12, Column: 2}}, Enabled: ptr(false), Loaded: ptr(true)},
			{Gate: domain.FeatureGate{Name: "ZGate", Stage: domain.StageAlpha}},
		},
		Running: true,
	}
	resp, err := f.clusterClient().GetComponentSettings(t.Context(), connect.NewRequest(&uiv1.GetComponentSettingsRequest{Component: "kube-apiserver"}))
	if err != nil {
		t.Fatal(err)
	}
	m := resp.Msg
	if !m.GetRunning() || len(m.GetFlags()) != 2 || len(m.GetFeatureGates()) != 2 {
		t.Fatalf("response = %v", m)
	}
	v := m.GetFlags()[0]
	if v.GetName() != "v" || v.GetType() != "Level" || v.GetDefault() != "0" || v.GetDescription() != "verbosity" || v.GetSection() != "Logs flags" ||
		v.Value == nil || v.GetValue() != "2" || v.Loaded == nil || v.GetLoaded() != "2" {
		t.Errorf("flag v = %v", v)
	}
	if a := m.GetFlags()[1]; a.Value != nil || a.Loaded != nil {
		t.Errorf("unset flag should carry neither value nor loaded: %v", a)
	}
	g := m.GetFeatureGates()[0]
	if g.GetName() != "AGate" || !g.GetDefault() || g.GetStage() != "beta" || !g.GetLockToDefault() ||
		g.GetKep().GetNumber() != 1234 || g.GetKep().GetUrl() != "https://example.invalid/kep" ||
		g.Enabled == nil || g.GetEnabled() || g.Loaded == nil || !g.GetLoaded() ||
		g.GetDefinition().GetPath() != "pkg/features/kube_features.go" || g.GetDefinition().GetLine() != 12 || g.GetDefinition().GetColumn() != 2 {
		t.Errorf("gate AGate = %v", g)
	}
	if z := m.GetFeatureGates()[1]; z.Enabled != nil || z.Loaded != nil || z.GetKep() != nil || z.GetDefinition() != nil {
		t.Errorf("unset gate should carry neither enabled, loaded, kep nor definition: %v", z)
	}
}

// ビルドしていないコンポーネントと、定義にないコンポーネントは、すぐに失敗を返す。
func TestComponentSettingsNeedBuiltKnownComponent(t *testing.T) {
	f := newFixture(t)
	client := f.clusterClient()
	for _, tc := range []struct {
		component string
		want      connect.Code
	}{
		{"kube-apiserver", connect.CodeFailedPrecondition},
		{"kaidoku-unknown", connect.CodeNotFound},
	} {
		_, err := client.GetComponentSettings(t.Context(), connect.NewRequest(&uiv1.GetComponentSettingsRequest{Component: tc.component}))
		if connect.CodeOf(err) != tc.want {
			t.Errorf("GetComponentSettings(%s): err = %v, want %v", tc.component, err, tc.want)
		}
		_, err = client.RebuildComponent(t.Context(), connect.NewRequest(&uiv1.RebuildComponentRequest{Component: tc.component}))
		if connect.CodeOf(err) != tc.want {
			t.Errorf("RebuildComponent(%s): err = %v, want %v", tc.component, err, tc.want)
		}
	}
	select {
	case c := <-f.cluster.rebuilt:
		t.Errorf("Rebuild was called for %+v", c)
	default:
	}
}

func TestGetComponentSettingsReportsErrors(t *testing.T) {
	f := newFixture(t)
	f.built("etcd")
	for _, tc := range []struct {
		err  error
		want connect.Code
	}{
		{errors.New("help broken"), connect.CodeInternal},
		{domain.ErrNotReady, connect.CodeFailedPrecondition},
	} {
		f.settings.err = tc.err
		_, err := f.clusterClient().GetComponentSettings(t.Context(), connect.NewRequest(&uiv1.GetComponentSettingsRequest{Component: "etcd"}))
		if connect.CodeOf(err) != tc.want {
			t.Errorf("settings error %v: err = %v, want %v", tc.err, err, tc.want)
		}
	}
}

// RebuildComponent は、ビルドし直しを裏で始めてすぐに返し、進行中はほかの操作を重ねない。
func TestRebuildComponent(t *testing.T) {
	f := newFixture(t)
	f.built("etcd", "kube-apiserver")
	client := f.clusterClient()
	ctx := t.Context()
	_, err := client.RebuildComponent(ctx, connect.NewRequest(&uiv1.RebuildComponentRequest{
		Component: "kube-apiserver",
		Settings:  &commonv1.Settings{Flags: map[string]string{"v": "4"}, FeatureGates: map[string]bool{"AGate": false}},
	}))
	if err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	select {
	case c := <-f.cluster.rebuilt:
		if c.name != "kube-apiserver" || c.settings.Flags["v"] != "4" || len(c.settings.Flags) != 1 ||
			c.settings.FeatureGates["AGate"] != false || len(c.settings.FeatureGates) != 1 {
			t.Errorf("Rebuild got %+v", c)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Rebuild was not called")
	}
	_, errRebuild := client.RebuildComponent(ctx, connect.NewRequest(&uiv1.RebuildComponentRequest{Component: "etcd"}))
	_, errStop := client.StopCluster(ctx, connect.NewRequest(&uiv1.StopClusterRequest{}))
	for name, err := range map[string]error{"rebuild": errRebuild, "stop": errStop} {
		if connect.CodeOf(err) != connect.CodeAborted {
			t.Errorf("%s while rebuilding: err = %v, want aborted", name, err)
		}
	}
}

// ビルドし直しの失敗は、rebuild の手順の失敗として UI に届く。
func TestFailedRebuildIsPublished(t *testing.T) {
	f := newFixture(t)
	f.built("etcd")
	f.cluster.rebuildErr = errors.New("build broke")
	msgs := watch(t, f.eventsClient())
	if _, err := f.clusterClient().RebuildComponent(t.Context(), connect.NewRequest(&uiv1.RebuildComponentRequest{Component: "etcd"})); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	m, ok := <-msgs
	if !ok {
		t.Fatal("stream closed before the failure")
	}
	e := m.GetEvent()
	if e.GetKind() != "cluster-progress" || !strings.Contains(e.GetData(), `"step":"rebuild"`) || !strings.Contains(e.GetData(), "build broke") {
		t.Fatalf("event = %v, want a failed rebuild with the reason", m)
	}
}

func TestNewRequiresSettings(t *testing.T) {
	events := eventrpc.New(eventrpc.Config{})
	catalog := failingCatalog{}
	_, err := httpapi.New(httpapi.Config{Cluster: newStub(), Components: catalog, Logs: newStubLogs(), Objects: objecttypesourcefake.New(), Submitter: objectsubmitterfake.New(), Traces: tracestorefake.New(), Events: events, Publisher: events, UI: fstest.MapFS{}, Port: port, Context: t.Context()})
	if err == nil || !strings.Contains(err.Error(), "Settings") {
		t.Errorf("err = %v, want Settings is required", err)
	}
}
