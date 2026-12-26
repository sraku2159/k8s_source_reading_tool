package usecasetest_test

import (
	"errors"
	"testing"

	codenavigatorfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/codenavigator/fake"
	featuregatefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/featuregatesource/fake"
	flagdefinitionfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/flagdefinitionsource/fake"
	kinddefinitionfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/kinddefinitionsource/fake"
	kindlayout "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/kinddefinitionsource/source"
	sourcebrowserfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/fake"
	sourcefetcherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcefetcher/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

const (
	refTypesFile     = "staging/src/k8s.io/api/core/v1/types.go"
	refInformerFile  = "staging/src/k8s.io/client-go/informers/core/v1/interface.go"
	refGenericFile   = "staging/src/k8s.io/client-go/informers/generic.go"
	refControllerApp = "cmd/kube-controller-manager/app/core.go"
	refControllerPkg = "pkg/controller/podgc/gc_controller.go"
	refControllerTst = "pkg/controller/podgc/gc_controller_test.go"
	refFeaturesFile  = "pkg/features/kube_features.go"
	refVersionedFile = "pkg/features/versioned_kube_features.go"
	refOptionsFile   = "cmd/kube-controller-manager/app/options/podgc.go"
)

// nameReferencesHarness は、kube-apiserver と kube-controller-manager を同じコミットからビルドした状態の
// NameReferences と、フェイクの参照検索。
type nameReferencesHarness struct {
	refs *usecase.NameReferences
}

func newNameReferencesHarness(t *testing.T) *nameReferencesHarness {
	t.Helper()
	repo := sourcefetcherfake.New(viewRemote, viewRemote)
	repo.Commit(domain.Commit{Hash: viewCommitA, Subject: "a"}, map[string]string{
		refTypesFile:    "package v1\n\ntype Pod struct{}\n",
		refInformerFile: "package v1\n\ntype Interface interface {\n\tPods() PodInformer\n}\n\nfunc (v *version) Pods() PodInformer {\n\treturn &podInformer{factory: v.factory}\n}\n",
		refGenericFile:  "package informers\n\nfunc (f *sharedInformerFactory) ForResource() { f.Core().V1().Pods() }\n",
		refControllerApp: "package app\n\n" +
			"func newPodGarbageCollectorController(ctx ControllerContext) {\n" +
			"\t_ = ctx.InformerFactory.Core().V1().Pods()\n" +
			"\t_ = ctx.InformerFactory.Core().V1().Pods()\n}\n",
		refControllerPkg: "package podgc\n\nfunc (gcc *PodGCController) gc() {\n\tif utilfeature.DefaultFeatureGate.Enabled(features.PodDisruptionConditions) {\n\t}\n}\n",
		refControllerTst: "package podgc\n\nfunc TestGC() { _ = f.Core().V1().Pods() }\n",
		refFeaturesFile:  "package features\n\nconst (\n\tPodDisruptionConditions featuregate.Feature = \"PodDisruptionConditions\"\n)\n",
		refVersionedFile: "package features\n\nvar gates = map[featuregate.Feature]featuregate.VersionedSpecs{\n\tPodDisruptionConditions: {},\n}\n",
		refOptionsFile: "package options\n\nfunc (o *PodGCControllerOptions) AddFlags(fs *pflag.FlagSet) {\n" +
			"\tfs.Int32Var(&o.TerminatedPodGCThreshold, \"terminated-pod-gc-threshold\", 1, \"help\")\n" +
			"}\n\nfunc (o *PodGCControllerOptions) ApplyTo(cfg *Config) {\n\tcfg.Threshold = o.TerminatedPodGCThreshold\n}\n",
	})
	accessor := domain.Position{File: refInformerFile, Line: 4, Column: 2}
	gateConst := domain.Position{File: refFeaturesFile, Line: 4, Column: 2}
	flagVar := domain.Position{File: refOptionsFile, Line: 4, Column: 17}
	factory := &navigatorFactory{results: func(n *codenavigatorfake.Navigator, _ string) {
		n.Set(codenavigatorfake.References, accessor,
			accessor,
			domain.Position{File: refGenericFile, Line: 3, Column: 60},
			domain.Position{File: refControllerPkg, Line: 3, Column: 1},
			domain.Position{File: refControllerApp, Line: 5, Column: 38},
			domain.Position{File: refControllerApp, Line: 4, Column: 38},
			// 同じ行の2つ目の参照は1つにまとめる。
			domain.Position{File: refControllerApp, Line: 4, Column: 50},
			domain.Position{File: refControllerTst, Line: 3, Column: 30},
		)
		n.Set(codenavigatorfake.References, gateConst,
			gateConst,
			domain.Position{File: refVersionedFile, Line: 4, Column: 2},
			domain.Position{File: refControllerPkg, Line: 4, Column: 54},
		)
		n.Set(codenavigatorfake.References, flagVar,
			flagVar,
			domain.Position{File: refOptionsFile, Line: 8, Column: 21},
		)
	}}
	sources := &sourceList{}
	sources.set(
		builtFrom("kube-apiserver", viewCommitA, viewDirA, false),
		builtFrom("kube-controller-manager", viewCommitA, viewDirA, false),
	)
	browser := sourcebrowserfake.New(repo)
	view, err := usecase.NewSourceView(sources, browser, factory.make)
	if err != nil {
		t.Fatalf("NewSourceView: %v", err)
	}
	t.Cleanup(func() { _ = view.Close() })
	kinds := kinddefinitionfake.New()
	kinds.Add(domain.GroupVersionKind{Version: "v1", Kind: "Pod"}, domain.Position{File: refTypesFile, Line: 3, Column: 6})
	kinds.Add(domain.GroupVersionKind{Version: "v1", Kind: "Node"}, domain.Position{File: refTypesFile, Line: 3, Column: 6})
	kinds.Add(domain.GroupVersionKind{Group: "apiregistration.k8s.io", Version: "v1", Kind: "APIService"},
		domain.Position{File: "staging/src/k8s.io/kube-aggregator/pkg/apis/apiregistration/v1/types.go", Line: 3, Column: 6})
	flags := flagdefinitionfake.New()
	flags.Add("kube-controller-manager", "terminated-pod-gc-threshold", domain.Position{File: refOptionsFile, Line: 4, Column: 43})
	flags.Add("kube-controller-manager", "no-variable", domain.Position{File: refOptionsFile, Line: 1, Column: 1})
	gates := featuregatefake.New()
	gates.Add(domain.FeatureGate{Name: "PodDisruptionConditions", Stage: domain.StageBeta, Definition: gateConst}, "kube-controller-manager")
	gates.Add(domain.FeatureGate{Name: "NoDefinition", Stage: domain.StageAlpha}, "kube-controller-manager")
	layouts, err := kindlayout.New(browser)
	if err != nil {
		t.Fatalf("kind layouts: %v", err)
	}
	refs, err := usecase.NewNameReferences(sources, browser, kinds, flags, gates, view, layouts.InformerFile)
	if err != nil {
		t.Fatalf("NewNameReferences: %v", err)
	}
	return &nameReferencesHarness{refs: refs}
}

type wantRef struct {
	file     string
	line     int
	function string
}

func checkRefs(t *testing.T, got usecase.References, component domain.ComponentName, want []wantRef) {
	t.Helper()
	if got.Component != component || !got.Searched {
		t.Fatalf("got component %s searched %v, want %s searched", got.Component, got.Searched, component)
	}
	if len(got.Items) != len(want) {
		t.Fatalf("got %d items %+v, want %d %+v", len(got.Items), got.Items, len(want), want)
	}
	for i, w := range want {
		g := got.Items[i]
		if g.Link.Position.File != w.file || g.Link.Position.Line != w.line || g.Function != w.function {
			t.Errorf("item %d = %s:%d %q, want %s:%d %q", i, g.Link.Position.File, g.Link.Position.Line, g.Function, w.file, w.line, w.function)
		}
	}
}

// TestNameReferencesKind は、kind の informer を取り出すメソッドを呼んでいる箇所を、囲む関数と一緒にパスと行の順で
// 返し、informers の中、テストのファイル、同じ行の2つ目を除くことを確かめる（#534 の「関連」）。
func TestNameReferencesKind(t *testing.T) {
	h := newNameReferencesHarness(t)
	got, err := h.refs.Kind(t.Context(), domain.GroupVersionKind{Version: "v1", Kind: "Pod"})
	if err != nil {
		t.Fatalf("Kind: %v", err)
	}
	checkRefs(t, got, "kube-apiserver", []wantRef{
		{refControllerApp, 4, "newPodGarbageCollectorController"},
		{refControllerApp, 5, "newPodGarbageCollectorController"},
		{refControllerPkg, 3, "(*PodGCController).gc"},
	})
}

// TestNameReferencesKindWithoutInformer は、informer を取り出すメソッドがない kind と、Go の型がない kind（CRD）と、informer の
// 置き場所がない kind を、探さなかった（Searched が false）として返すことを確かめる。
func TestNameReferencesKindWithoutInformer(t *testing.T) {
	h := newNameReferencesHarness(t)
	for _, gvk := range []domain.GroupVersionKind{
		{Version: "v1", Kind: "Node"}, {Group: "example.com", Version: "v1", Kind: "Widget"},
		{Group: "apiregistration.k8s.io", Version: "v1", Kind: "APIService"},
	} {
		got, err := h.refs.Kind(t.Context(), gvk)
		if err != nil {
			t.Fatalf("Kind %s: %v", gvk.Kind, err)
		}
		if got.Searched || len(got.Items) != 0 {
			t.Errorf("Kind %s = %+v, want not searched", gvk.Kind, got)
		}
	}
}

// TestNameReferencesFeatureGate は、feature gate の const を参照している箇所を返し、定義のパッケージの中（一覧への
// 登録）を除くことを確かめる。定義の位置が分からなければ探さない。
func TestNameReferencesFeatureGate(t *testing.T) {
	h := newNameReferencesHarness(t)
	got, err := h.refs.FeatureGate(t.Context(), "kube-controller-manager", "PodDisruptionConditions")
	if err != nil {
		t.Fatalf("FeatureGate: %v", err)
	}
	checkRefs(t, got, "kube-controller-manager", []wantRef{{refControllerPkg, 4, "(*PodGCController).gc"}})

	none, err := h.refs.FeatureGate(t.Context(), "kube-controller-manager", "NoDefinition")
	if err != nil || none.Searched {
		t.Errorf("FeatureGate without definition = %+v %v, want not searched", none, err)
	}
	if _, err := h.refs.FeatureGate(t.Context(), "kube-controller-manager", "Missing"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("FeatureGate of a missing gate: got %v, want ErrNotFound", err)
	}
}

// TestNameReferencesFlag は、起動オプションの値を入れる変数を参照している箇所を返し、登録の行は除くことを確かめる。
// 変数を読み取れない起動オプションは探さない。
func TestNameReferencesFlag(t *testing.T) {
	h := newNameReferencesHarness(t)
	got, err := h.refs.Flag(t.Context(), "kube-controller-manager", "terminated-pod-gc-threshold")
	if err != nil {
		t.Fatalf("Flag: %v", err)
	}
	checkRefs(t, got, "kube-controller-manager", []wantRef{{refOptionsFile, 8, "(*PodGCControllerOptions).ApplyTo"}})

	none, err := h.refs.Flag(t.Context(), "kube-controller-manager", "no-variable")
	if err != nil || none.Searched {
		t.Errorf("Flag without a variable = %+v %v, want not searched", none, err)
	}
	if _, err := h.refs.Flag(t.Context(), "kube-scheduler", "x"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Flag of a component not built: got %v, want ErrNotFound", err)
	}
	if _, err := h.refs.Flag(t.Context(), "kube-controller-manager", ""); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Flag with no name: got %v, want ErrInvalidArgument", err)
	}
}
