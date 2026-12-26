package usecasetest_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	sourcecatalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcecatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// newPreviewer は、h のクラスタの StartPreviewer を作る。options は、入力を変えるもの。
func newPreviewer(t *testing.T, h *harness, options ...func(*usecase.StartPreviewConfig)) *usecase.StartPreviewer {
	t.Helper()
	sources, err := sourcecatalogfake.New(sourcecatalogfake.ControlPlaneSources()...)
	if err != nil {
		t.Fatal(err)
	}
	cfg := usecase.StartPreviewConfig{Cluster: h.cluster, Catalog: h.catalog, Sources: sources, Data: h.runtime}
	for _, o := range options {
		o(&cfg)
	}
	p, err := usecase.NewStartPreviewer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// outlook は、コンポーネント1つの見込みのうち、比べるもの。
type outlook struct {
	build   domain.BuildOutlook
	reason  domain.BuildReason
	planned string
	running bool
}

// checkPreview は、コンポーネントごとの見込みを want と比べる。want にないコンポーネントは rest と比べる。
func checkPreview(t *testing.T, got usecase.StartPreview, want map[domain.ComponentName]outlook, rest outlook) {
	t.Helper()
	if len(got.Components) != len(names()) {
		t.Fatalf("components = %+v, want every component", got.Components)
	}
	for _, c := range got.Components {
		w, ok := want[c.Component]
		if !ok {
			w = rest
		}
		if g := (outlook{c.Build, c.Reason, c.Planned.Spec.Ref, c.Running}); g != w || c.Planned.Known != (w.planned != "") {
			t.Errorf("%s = %+v (known %v), want %+v", c.Component, g, c.Planned.Known, w)
		}
	}
}

func kubernetesAt(ref string) domain.SourcePins {
	return pins(domain.SourceSpec{Location: upstream, Ref: ref}, domain.SourceSpec{})
}

// まだ起動していなければ、すべてビルドし、データはない。
func TestPreviewBeforeTheFirstStart(t *testing.T) {
	h := newHarness(t)
	got, err := newPreviewer(t, h).Preview(testContext(t), kubernetesAt("v1.36.0"))
	if err != nil {
		t.Fatal(err)
	}
	first := outlook{build: domain.BuildNeeded, reason: domain.BuildReasonFirst}
	rest := first
	rest.planned = "v1.36.0"
	checkPreview(t, got, map[domain.ComponentName]outlook{etcd: first}, rest)
	if len(got.Data) != 0 {
		t.Errorf("data = %+v, want none", got.Data)
	}
}

// まだ起動していなくても、選んだバージョンのソースが手元にあれば、それに書かれた etcd のバージョンまで決まる。ブランチは、起動の
// ときに進んでいることがあるので、手元にあっても決めない。
func TestPreviewReadsTheDependencyFromLocalSources(t *testing.T) {
	h := newHarness(t)
	var asked []string
	local := func(cfg *usecase.StartPreviewConfig) {
		cfg.LocalDependency = func(_ context.Context, rule domain.DependencyRule, from domain.SourceSpec) (domain.DependencyVersion, error) {
			asked = append(asked, from.Ref)
			if from.Ref != "v1.20.15" {
				return domain.DependencyVersion{}, domain.ErrNotFound
			}
			return domain.DependencyVersion{Name: rule.Name, Version: "3.4.13"}, nil
		}
	}
	for ref, wantEtcd := range map[string]string{"v1.20.15": "v3.4.13", "v1.19.0": "", "master": ""} {
		got, err := newPreviewer(t, h, local).Preview(testContext(t), kubernetesAt(ref))
		if err != nil {
			t.Fatal(err)
		}
		first := outlook{build: domain.BuildNeeded, reason: domain.BuildReasonFirst, planned: ref}
		ofEtcd := first
		ofEtcd.planned = wantEtcd
		checkPreview(t, got, map[domain.ComponentName]outlook{etcd: ofEtcd}, first)
	}
	if slices.Contains(asked, "master") {
		t.Errorf("read the dependency of a branch: %q", asked)
	}
}

// ビルドに使う Go は、指すコミットの動かない参照先のソースが手元にあるときだけ決まる。同じ参照先は1回だけ読む。
func TestPreviewReadsTheGoFromLocalSources(t *testing.T) {
	h := newHarness(t)
	replaced := domain.GoChoice{Version: "1.8.7", Declared: "1.7.5", Reason: "no arm64 release"}
	var asked []string
	local := func(cfg *usecase.StartPreviewConfig) {
		cfg.LocalGo = func(_ context.Context, spec domain.SourceSpec) (domain.GoChoice, error) {
			asked = append(asked, spec.Ref)
			if spec.Ref != "v1.6.0" {
				return domain.GoChoice{}, domain.ErrNotFound
			}
			return replaced, nil
		}
	}
	for ref, want := range map[string]*domain.GoChoice{"v1.6.0": &replaced, "v1.7.0": nil, "master": nil} {
		got, err := newPreviewer(t, h, local).Preview(testContext(t), kubernetesAt(ref))
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range got.Components {
			w := want
			if c.Component == etcd { // 従うバージョンが、まだ決まらない。
				w = nil
			}
			// 手元にないと書くのは、指すコミットの動かない参照先を探して、なかったときだけ。
			if notLocal := ref == "v1.7.0" && c.Component != etcd; c.NotLocal != notLocal {
				t.Errorf("%s of %s: NotLocal = %v, want %v", c.Component, ref, c.NotLocal, notLocal)
			}
			if (c.Go == nil) != (w == nil) || w != nil && *c.Go != *w {
				t.Errorf("%s of %s: Go = %+v, want %+v", c.Component, ref, c.Go, w)
			}
		}
	}
	slices.Sort(asked)
	if want := []string{"v1.6.0", "v1.7.0"}; !slices.Equal(asked, want) {
		t.Errorf("read the Go of %q, want %q", asked, want)
	}
}

// 起動したあとは、同じバージョンなら前のビルドを使い、変えたものだけをビルドする。見込みは、起動して起きることと合う。
func TestPreviewAfterAStart(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "v1.37.0"}); err != nil {
		t.Fatal(err)
	}
	previewer := newPreviewer(t, h)
	preview := func(p domain.SourcePins) usecase.StartPreview {
		t.Helper()
		got, err := previewer.Preview(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	same := outlook{domain.BuildReused, domain.BuildReasonSame, "v1.37.0", true}
	sameEtcd := outlook{domain.BuildReused, domain.BuildReasonSame, "v3.6.9", true}
	checkPreview(t, preview(kubernetesAt("v1.37.0")), map[domain.ComponentName]outlook{etcd: sameEtcd}, same)

	mixed := kubernetesAt("v1.37.0")
	mixed.Components = map[domain.ComponentName]domain.SourceSpec{kcm: {Location: upstream, Ref: "v1.36.0"}}
	checkPreview(t, preview(mixed), map[domain.ComponentName]outlook{
		etcd: sameEtcd, kcm: {domain.BuildNeeded, domain.BuildReasonChanged, "v1.36.0", true},
	}, same)

	older := preview(kubernetesAt("v1.36.0"))
	checkPreview(t, older, map[domain.ComponentName]outlook{
		etcd: {domain.BuildUndecided, domain.BuildReasonFollows, "", true},
	}, outlook{domain.BuildNeeded, domain.BuildReasonChanged, "v1.36.0", true})
	// フェイクの実行環境は、どのコンポーネントにもデータを持たせるので、etcd のものだけを見る。
	i := slices.IndexFunc(older.Data, func(d usecase.DataPreview) bool { return d.Component == etcd })
	if i < 0 || older.Data[i].Incomplete || len(older.Data[i].Sources) != 2 {
		t.Fatalf("data = %+v, want the data of etcd written by two sources", older.Data)
	}
	for _, s := range older.Data[i].Sources {
		want := map[domain.SourceName]struct {
			ref   string
			order domain.DataOrder
		}{"etcd": {"v3.6.9", domain.DataOrderUnknown}, "kubernetes": {"v1.37.0", domain.DataOlder}}[s.Source]
		if s.Newest.Ref != want.ref || s.Order != want.order {
			t.Errorf("data written by %s = %+v, want %+v", s.Source, s, want)
		}
	}

	if err := h.cluster.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	for _, c := range preview(kubernetesAt("v1.37.0")).Components {
		if c.Running {
			t.Errorf("%s is running after Stop", c.Component)
		}
	}
}

// 一部のコンポーネントだけビルドに成功した起動のあとは、成功したものは新しいビルドを、残りは前のビルドを見込みに使う。
func TestPreviewAfterAPartlyFailedStart(t *testing.T) {
	h := newHarness(t, failBuildOf(kcm, commit136))
	ctx := testContext(t)
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "v1.37.0"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "v1.36.0"}); err == nil {
		t.Fatal("Start succeeded, want the build of kube-controller-manager to fail")
	}
	previewer := newPreviewer(t, h)
	for _, ref := range []string{"v1.36.0", "v1.37.0"} {
		preview, err := previewer.Preview(ctx, kubernetesAt(ref))
		if err != nil {
			t.Fatal(err)
		}
		before := map[domain.ComponentName]int{}
		for _, n := range names() {
			before[n] = h.observed.buildCount(n)
		}
		_, startErr := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: ref})
		for _, c := range preview.Components {
			if startErr != nil && c.Component != etcd && c.Component != apiserverName && c.Component != kcm {
				continue // kube-controller-manager のビルドに失敗したので、そのあとのコンポーネントまで進まない。
			}
			built := h.observed.buildCount(c.Component) > before[c.Component]
			if c.Build != domain.BuildUndecided && built != (c.Build == domain.BuildNeeded) {
				t.Errorf("%s: %s was built = %v, want the preview %q", ref, c.Component, built, c.Build)
			}
		}
	}
}

func TestPreviewRejectsUnknownNames(t *testing.T) {
	previewer := newPreviewer(t, newHarness(t))
	for name, p := range map[string]domain.SourcePins{
		"source":    {Sources: map[domain.SourceName]domain.SourceSpec{"containerd": tag("v2.0.0")}},
		"component": {Components: map[domain.ComponentName]domain.SourceSpec{"kubelet": tag("v1.36.0")}},
	} {
		if _, err := previewer.Preview(testContext(t), p); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("unknown %s: err = %v, want ErrNotFound", name, err)
		}
	}
}

// バックエンドを起動し直した直後は、使えるビルドがなくても、最後に起動したバージョンが分かる。確認に「どのバージョンから変わるか」を
// 出せるように、それを前のバージョンとして返す。
func TestPreviewShowsTheVersionOfTheLastBackend(t *testing.T) {
	h := newHarness(t, upstreamDefault())
	h.config.SaveLastStarted = func(last usecase.LastStart) error {
		h.config.LastStarted = last
		return nil
	}
	h.restartBackend()
	if _, err := h.start(testContext(t), tag("v1.37.0")); err != nil {
		t.Fatal(err)
	}
	h.restartBackend()
	got, err := newPreviewer(t, h).Preview(testContext(t), kubernetesAt("v1.36.0"))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range got.Components {
		want := "v1.37.0"
		if c.Component == etcd {
			want = "v3.6.9"
		}
		if c.Previous == nil || c.Previous.Ref != want || c.Reason != domain.BuildReasonFirst && c.Component != etcd {
			t.Errorf("%s: previous = %+v, reason = %q; want %s and the first build", c.Component, c.Previous, c.Reason, want)
		}
	}
}
