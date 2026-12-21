package usecasetest_test

import (
	"context"
	"errors"
	"maps"
	"testing"

	featuregatefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/featuregatesource/fake"
	flagdocfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/flagdocsource/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// TestComponentSettingsView は、要件の「各コンポーネントの設定値を、値、デフォルト値、説明とともに表示します」
// 「各コンポーネントの feature gate を、有効かどうか、参照先でのデフォルト値、段階とともに表示します」
// 「各コンポーネントが起動時に読み込んだ設定値を確認できます」行を確かめる。ビルドの前は前提が済んでいないと返し、
// 起動後は参照先の説明に、指定した値と起動時に読み込んだ値を重ねて返し、ビルドし直すと両方が変わり、
// 止めると読み込んだ値だけが消える。
func TestComponentSettingsView(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	flags := flagdocfake.New()
	flags.Add(kcm,
		domain.FlagDoc{Name: "concurrent-deployment-syncs", Type: "int32", Default: "5", Description: "deployments to sync concurrently"},
		domain.FlagDoc{Name: "address", Type: "string", Default: "0.0.0.0"},
	)
	gates := featuregatefake.New()
	gates.Add(domain.FeatureGate{Name: "ZGate", Default: false, Stage: "ALPHA"}, kcm)
	gates.Add(domain.FeatureGate{Name: "AGate", Default: true, Stage: "BETA"}, kcm)
	view, err := usecase.NewComponentSettingsView(h.cluster, h.catalog, flags, gates, h.runtime)
	if err != nil {
		t.Fatalf("NewComponentSettingsView: %v", err)
	}

	if _, err := view.Get(ctx, kcm); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("Get before Start: got %v, want ErrNotReady", err)
	}

	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	got, err := view.Get(ctx, kcm)
	if err != nil {
		t.Fatalf("Get after Start: %v", err)
	}
	if !got.Running {
		t.Errorf("Running = false after Start")
	}
	if len(got.Flags) != 2 || got.Flags[0].Doc.Name != "concurrent-deployment-syncs" || got.Flags[1].Doc.Name != "address" {
		t.Fatalf("Flags are not in the --help order: %+v", got.Flags)
	}
	if f := got.Flags[0]; f.Value != nil || f.Loaded != nil || f.Doc.Default != "5" {
		t.Errorf("before any change, %+v should have no value and no loaded value (the default is used)", f)
	}
	if len(got.FeatureGates) != 2 || got.FeatureGates[0].Gate.Name != "AGate" || got.FeatureGates[1].Gate.Name != "ZGate" {
		t.Fatalf("FeatureGates are not sorted by name: %+v", got.FeatureGates)
	}

	settings := domain.Settings{
		Flags:        map[string]string{"concurrent-deployment-syncs": "10"},
		FeatureGates: map[string]bool{"ZGate": true},
	}
	if _, err := h.cluster.Rebuild(ctx, kcm, settings); err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
	got, err = view.Get(ctx, kcm)
	if err != nil {
		t.Fatalf("Get after Rebuild: %v", err)
	}
	if f := got.Flags[0]; f.Value == nil || *f.Value != "10" || f.Loaded == nil || *f.Loaded != "10" {
		t.Errorf("after Rebuild, %s: value %v loaded %v, want 10 and 10", f.Doc.Name, deref(f.Value), deref(f.Loaded))
	}
	if f := got.Flags[1]; f.Value != nil || f.Loaded != nil {
		t.Errorf("after Rebuild, unchanged %s: value %v loaded %v, want neither", f.Doc.Name, deref(f.Value), deref(f.Loaded))
	}
	if g := got.FeatureGates[1]; g.Enabled == nil || !*g.Enabled || g.Loaded == nil || !*g.Loaded {
		t.Errorf("after Rebuild, ZGate: enabled %v loaded %v, want true and true", deref(g.Enabled), deref(g.Loaded))
	}
	if g := got.FeatureGates[0]; g.Enabled != nil || g.Loaded != nil {
		t.Errorf("after Rebuild, unchanged AGate: enabled %v loaded %v, want neither", deref(g.Enabled), deref(g.Loaded))
	}

	// 止めても一覧と指定した値は見られ、読み込んだ値だけがなくなる。
	if err := h.cluster.Stop(ctx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	got, err = view.Get(ctx, kcm)
	if err != nil {
		t.Fatalf("Get after Stop: %v", err)
	}
	if got.Running {
		t.Errorf("Running = true after Stop")
	}
	if f := got.Flags[0]; f.Value == nil || *f.Value != "10" || f.Loaded != nil {
		t.Errorf("after Stop, %s: value %v loaded %v, want 10 and none", f.Doc.Name, deref(f.Value), deref(f.Loaded))
	}
}

// TestComponentSettingsViewLongPauseFlags は、leader election に加わるコンポーネントにだけ、長く止めるときの
// 設定値を返し、そのうち参照先の --help にない名前は外すことを確かめる（#124、0005 の案B）。
func TestComponentSettingsViewLongPauseFlags(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	flags := flagdocfake.New()
	// --help に retry period がない参照先を模す。
	flags.Add(kcm,
		domain.FlagDoc{Name: "leader-elect-lease-duration", Type: "duration", Default: "15s"},
		domain.FlagDoc{Name: "leader-elect-renew-deadline", Type: "duration", Default: "10s"},
	)
	flags.Add("etcd", domain.FlagDoc{Name: "data-dir", Type: "string"})
	view, err := usecase.NewComponentSettingsView(h.cluster, h.catalog, flags, featuregatefake.New(), h.runtime)
	if err != nil {
		t.Fatalf("NewComponentSettingsView: %v", err)
	}
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	got, err := view.Get(ctx, kcm)
	if err != nil {
		t.Fatalf("Get %s: %v", kcm, err)
	}
	want := map[string]string{"leader-elect-lease-duration": "3600s", "leader-elect-renew-deadline": "3000s"}
	if !maps.Equal(got.LongPauseFlags, want) {
		t.Errorf("LongPauseFlags of %s = %v, want %v", kcm, got.LongPauseFlags, want)
	}
	got, err = view.Get(ctx, "etcd")
	if err != nil {
		t.Fatalf("Get etcd: %v", err)
	}
	if got.LongPauseFlags != nil {
		t.Errorf("LongPauseFlags of etcd = %v, want nil (etcd does not take part in leader election)", got.LongPauseFlags)
	}
}

// TestComponentSettingsViewReturnsUnexpectedErrors は、説明が読めないなどの失敗を隠さずに返すことを確かめる。
func TestComponentSettingsViewReturnsUnexpectedErrors(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	boom := errors.New("boom")
	view, err := usecase.NewComponentSettingsView(h.cluster, h.catalog, flagdocfake.New(), featuregatefake.New(), failingLoaded{err: boom})
	if err != nil {
		t.Fatalf("NewComponentSettingsView: %v", err)
	}
	if _, err := view.Get(ctx, kcm); !errors.Is(err, boom) {
		t.Errorf("Get with a failing supervisor: got %v, want %v", err, boom)
	}
	if _, err := usecase.NewComponentSettingsView(h.cluster, h.catalog, nil, featuregatefake.New(), h.runtime); err == nil {
		t.Errorf("NewComponentSettingsView without flags: got nil error")
	}
}

type failingLoaded struct{ err error }

func (f failingLoaded) LoadedSettings(context.Context, domain.ComponentName) (domain.Settings, error) {
	return domain.Settings{}, f.err
}

func deref[V any](p *V) any {
	if p == nil {
		return nil
	}
	return *p
}
