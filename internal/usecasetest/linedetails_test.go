package usecasetest_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	featuregatefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/featuregatesource/fake"
	lineinfofake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/lineinfosource/fake"
	sourcebrowserfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/fake"
	sourcefetcherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcefetcher/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

const gatedFile = "pkg/registry/core/pod/strategy.go"

type lineDetailsHarness struct {
	details *usecase.LineDetails
	sources *sourceList
	repo    *sourcefetcherfake.Repository
	info    *lineinfofake.Source
	gates   *featuregatefake.Source
}

func newLineDetailsHarness(t *testing.T) *lineDetailsHarness {
	t.Helper()
	repo := sourcefetcherfake.New(viewRemote, viewRemote)
	repo.Commit(domain.Commit{Hash: viewCommitA, Subject: "a"}, map[string]string{
		gatedFile: "package pod\n" +
			"\n" +
			"func dropDisabled() {\n" +
			"\tif !utilfeature.DefaultFeatureGate.Enabled(features.PodLevelResources) && !utilfeature.DefaultFeatureGate.Enabled(features.NotAGate) {\n" +
			"\t\treturn\n" +
			"\t}\n" +
			"}\n",
	})
	h := &lineDetailsHarness{
		sources: &sourceList{},
		repo:    repo,
		info:    lineinfofake.New(),
		gates:   featuregatefake.New(),
	}
	h.sources.set(builtFrom("kube-apiserver", viewCommitA, viewDirA, false))
	details, err := usecase.NewLineDetails(h.sources, sourcebrowserfake.New(repo), h.info, h.gates)
	if err != nil {
		t.Fatalf("NewLineDetails: %v", err)
	}
	h.details = details
	return h
}

// TestLineDetailsInfo は、拡張性の受入条件の「周辺情報の取得元をフェイク実装に差し替えて、ソースコードの行を選ぶ」
// （フェイクの取得元が返した PR と KEP が表示される）を確かめる。参照先は、そのコンポーネントの最後のビルドのもの。
func TestLineDetailsInfo(t *testing.T) {
	h := newLineDetailsHarness(t)
	want := domain.LineInfo{PullRequests: []domain.PullRequest{{
		Number:   123456,
		Title:    "Add pod level resources",
		URL:      viewRemote + "/pull/123456",
		MergedAt: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC),
		KEPs:     []domain.KEP{{Number: 2837, Title: "Pod Level Resources", URL: "https://github.com/kubernetes/enhancements/issues/2837"}},
	}}}
	h.info.Set(viewCommitA, gatedFile, 4, want)
	got, err := h.details.Info(testContext(t), "kube-apiserver", gatedFile, 4)
	if err != nil {
		t.Fatalf("Info: %v", err)
	}
	if len(got.PullRequests) != 1 || got.PullRequests[0].Number != 123456 ||
		!slices.Equal(got.PullRequests[0].KEPs, want.PullRequests[0].KEPs) {
		t.Errorf("Info = %+v, want %+v", got, want)
	}
	h.sources.set(builtFrom("kube-apiserver", viewCommitB, viewDirB, false))
	if got, err := h.details.Info(testContext(t), "kube-apiserver", gatedFile, 4); err != nil || len(got.PullRequests) != 0 {
		t.Errorf("Info after rebuild = %+v, %v; want the new build's (empty) info", got, err)
	}
}

// TestLineDetailsFeatureGates は、受入条件の「feature gate を判定している行を開く」（その feature gate の参照先での
// デフォルト値、段階、関連する KEP が表示される）を確かめる。参照先で引けない名前は返さない。
func TestLineDetailsFeatureGates(t *testing.T) {
	h := newLineDetailsHarness(t)
	gate := domain.FeatureGate{Name: "PodLevelResources", Default: true, Stage: domain.StageBeta,
		KEP: &domain.KEP{Number: 2837, Title: "Pod Level Resources", URL: "https://github.com/kubernetes/enhancements/issues/2837"}}
	h.gates.Add(gate, "kube-apiserver")
	ctx := testContext(t)
	got, err := h.details.FeatureGates(ctx, "kube-apiserver", gatedFile, 4)
	if err != nil {
		t.Fatalf("FeatureGates: %v", err)
	}
	if len(got) != 1 || got[0].Name != gate.Name || got[0].Default != gate.Default || got[0].Stage != gate.Stage || got[0].KEP == nil || *got[0].KEP != *gate.KEP {
		t.Errorf("FeatureGates = %+v, want only %+v", got, gate)
	}
	if got, err := h.details.FeatureGates(ctx, "kube-apiserver", gatedFile, 5); err != nil || len(got) != 0 {
		t.Errorf("FeatureGates(line without a check) = %+v, %v; want none", got, err)
	}
}

// failingInfo は、取得に失敗する周辺情報の取得元（GitHub の認証情報がないときなど）。
type failingInfo struct{}

func (failingInfo) ForLine(context.Context, domain.ResolvedSource, string, int) (domain.LineInfo, error) {
	return domain.LineInfo{}, errors.New("no token")
}

// TestLineDetailsFeatureGatesWithoutInfo は、周辺情報の取得元が失敗しても、feature gate は返せることを確かめる。
func TestLineDetailsFeatureGatesWithoutInfo(t *testing.T) {
	h := newLineDetailsHarness(t)
	h.gates.Add(domain.FeatureGate{Name: "PodLevelResources", Stage: domain.StageBeta})
	details, err := usecase.NewLineDetails(h.sources, sourcebrowserfake.New(h.repo), failingInfo{}, h.gates)
	if err != nil {
		t.Fatalf("NewLineDetails: %v", err)
	}
	ctx := testContext(t)
	if _, err := details.Info(ctx, "kube-apiserver", gatedFile, 4); err == nil {
		t.Error("Info with a failing source succeeded")
	}
	if got, err := details.FeatureGates(ctx, "kube-apiserver", gatedFile, 4); err != nil || len(got) != 1 {
		t.Errorf("FeatureGates = %+v, %v; want PodLevelResources", got, err)
	}
}

// TestLineDetailsRejects は、引けない行の error の種類を確かめる。
func TestLineDetailsRejects(t *testing.T) {
	h := newLineDetailsHarness(t)
	ctx := testContext(t)
	cases := []struct {
		name      string
		component domain.ComponentName
		path      string
		line      int
		want      error
	}{
		{"not built", "etcd", gatedFile, 1, domain.ErrNotFound},
		{"absolute path", "kube-apiserver", "/" + gatedFile, 1, domain.ErrInvalidPath},
		{"line before the first", "kube-apiserver", gatedFile, 0, domain.ErrInvalidArgument},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := h.details.Info(ctx, c.component, c.path, c.line); !errors.Is(err, c.want) {
				t.Errorf("Info error = %v, want %v", err, c.want)
			}
			if _, err := h.details.FeatureGates(ctx, c.component, c.path, c.line); !errors.Is(err, c.want) {
				t.Errorf("FeatureGates error = %v, want %v", err, c.want)
			}
		})
	}
	if _, err := h.details.FeatureGates(ctx, "kube-apiserver", gatedFile, 8); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("FeatureGates(past the last line) error = %v, want ErrInvalidArgument", err)
	}
	if _, err := h.details.FeatureGates(ctx, "kube-apiserver", "pkg/missing.go", 1); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("FeatureGates(missing file) error = %v, want ErrNotFound", err)
	}
}

// TestFeatureGateNames は、行から feature gate の名前を取り出す決まりを確かめる。
func TestFeatureGateNames(t *testing.T) {
	cases := []struct {
		line string
		want []string
	}{
		{"\tif utilfeature.DefaultFeatureGate.Enabled(features.PodLevelResources) {", []string{"PodLevelResources"}},
		{"if feature.DefaultFeatureGate.Enabled(genericfeatures.APIListChunking) && utilfeature.DefaultFeatureGate.Enabled(features.SidecarContainers) {", []string{"APIListChunking", "SidecarContainers"}},
		{"return clientfeatures.FeatureGates().Enabled( clientfeatures.WatchListClient )", []string{"WatchListClient"}},
		{"if DefaultFeatureGate.Enabled(ServerSideApply) {", []string{"ServerSideApply"}},
		{"a.Enabled(features.X) || b.Enabled(features.X)", []string{"X"}},
		{"if c.Enabled(lowercaseName) {", nil},
		{"if features.Enabled() {", nil},
		{"// PodLevelResources を判定する", nil},
		{"enabled := gate.Enabled(features.PodLevelResources, extra)", nil},
	}
	for _, c := range cases {
		if got := usecase.FeatureGateNames(c.line); !slices.Equal(got, c.want) {
			t.Errorf("FeatureGateNames(%q) = %q, want %q", c.line, got, c.want)
		}
	}
}

// TestNewLineDetailsRequiresInputs は、入力に欠けがあれば NewLineDetails が error を返すことを確かめる。
func TestNewLineDetailsRequiresInputs(t *testing.T) {
	browser := sourcebrowserfake.New(sourcefetcherfake.New(viewRemote, viewRemote))
	info, gates := lineinfofake.New(), featuregatefake.New()
	for name, f := range map[string]func() (*usecase.LineDetails, error){
		"sources": func() (*usecase.LineDetails, error) { return usecase.NewLineDetails(nil, browser, info, gates) },
		"browser": func() (*usecase.LineDetails, error) { return usecase.NewLineDetails(&sourceList{}, nil, info, gates) },
		"info": func() (*usecase.LineDetails, error) {
			return usecase.NewLineDetails(&sourceList{}, browser, nil, gates)
		},
		"gates": func() (*usecase.LineDetails, error) { return usecase.NewLineDetails(&sourceList{}, browser, info, nil) },
	} {
		if _, err := f(); err == nil {
			t.Errorf("NewLineDetails without %s succeeded", name)
		}
	}
}
