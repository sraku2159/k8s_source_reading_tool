package source_test

import (
	"context"
	"errors"
	"fmt"
	"path"
	"reflect"
	"regexp"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/featuregatesource/source"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceversion"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// files は、コミットとパスからファイルの中身を引く Browser。
type files map[string]map[string]string

func (f files) ReadFile(_ context.Context, src domain.ResolvedSource, path string) ([]byte, error) {
	body, ok := f[src.Commit][path]
	if !ok {
		return nil, fmt.Errorf("%s at %s: %w", path, src.Commit, domain.ErrNotFound)
	}
	return []byte(body), nil
}

// ListDir は、dir のすぐ下のファイルの名前を返す。
func (f files) ListDir(_ context.Context, src domain.ResolvedSource, dir string) ([]domain.DirEntry, error) {
	var out []domain.DirEntry
	for p := range f[src.Commit] {
		if path.Dir(p) == path.Clean(dir) {
			out = append(out, domain.DirEntry{Name: path.Base(p)})
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("directory %q at %s: %w", dir, src.Commit, domain.ErrNotFound)
	}
	return out, nil
}

// kubeFeatures と genericFeatures は、v1.36.0 の pkg/features と apiserver の kube_features.go を縮めた形。
const kubeFeatures = `package features

import (
	genericfeatures "k8s.io/apiserver/pkg/features"
	"k8s.io/apimachinery/pkg/util/version"
	"k8s.io/component-base/featuregate"
)

const (
	// owner: @someone
	// kep: http://kep.k8s.io/4006
	//
	// Enables something.
	SampleBeta featuregate.Feature = "SampleBeta"

	// owner: @someone
	RuntimeClassInImageCriAPI featuregate.Feature = "RuntimeClassInImageCriApi"

	SamplePreAlpha featuregate.Feature = "SamplePreAlpha"
)

var enabled = true

var defaultVersionedKubernetesFeatureGates = map[featuregate.Feature]featuregate.VersionedSpecs{
	SampleBeta: {
		{Version: version.MustParse("1.29"), Default: false, PreRelease: featuregate.Alpha},
		{Version: version.MajorMinor(1, 31), Default: enabled, PreRelease: featuregate.Beta},
	},
	RuntimeClassInImageCriAPI: {
		{Version: version.MustParse("1.29"), Default: false, PreRelease: featuregate.Alpha},
	},
	SamplePreAlpha: {
		{Version: version.MustParse("1.36"), Default: false, PreRelease: featuregate.PreAlpha},
	},
	genericfeatures.SampleGeneric: {
		{Version: version.MustParse("1.20"), Default: true, PreRelease: featuregate.GA, LockToDefault: true},
	},
}
`

const genericFeatures = `package features

const (
	// kep: https://github.com/kubernetes/enhancements/issues/1111
	SampleGeneric featuregate.Feature = "SampleGeneric"
	SampleDeprecated featuregate.Feature = "SampleDeprecated"
)

func featureGates() map[featuregate.Feature]featuregate.VersionedSpecs {
	return map[featuregate.Feature]featuregate.VersionedSpecs{
		SampleGeneric: {
			{Version: version.MustParse("1.20"), Default: true, PreRelease: featuregate.GA, LockToDefault: true},
		},
		SampleDeprecated: {
			{Version: version.MustParse("1.30"), Default: true, PreRelease: featuregate.Deprecated},
		},
	}
}
`

// etcdFeatures は、etcd v3.6.0 の server/features/etcd_features.go を縮めた形。
const etcdFeatures = `package features

const (
	// owner: @someone
	// main PR: https://github.com/etcd-io/etcd/pull/18279
	StopGRPCServiceOnDefrag featuregate.Feature = "StopGRPCServiceOnDefrag"
	TxnModeWriteWithSharedBuffer featuregate.Feature = "TxnModeWriteWithSharedBuffer"
)

var (
	DefaultEtcdServerFeatureGates = map[featuregate.Feature]featuregate.FeatureSpec{
		StopGRPCServiceOnDefrag:      {Default: false, PreRelease: featuregate.Alpha},
		TxnModeWriteWithSharedBuffer: {Default: true, PreRelease: featuregate.Beta},
	}
	ExperimentalFlagToFeatureMap = map[string]featuregate.Feature{
		"experimental-stop-grpc-service-on-defrag": StopGRPCServiceOnDefrag,
	}
)
`

const (
	kubeCommit = "1111111111111111111111111111111111111111"
	etcdCommit = "2222222222222222222222222222222222222222"
)

var repo = files{
	kubeCommit: {
		"pkg/features/kube_features.go":                              kubeFeatures,
		"staging/src/k8s.io/apiserver/pkg/features/kube_features.go": genericFeatures,
	},
	etcdCommit: {"server/features/etcd_features.go": etcdFeatures},
}

func newSource(t *testing.T) *source.Source {
	t.Helper()
	s, err := source.New(repo, sourceversion.KubeVersionRules)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestContract(t *testing.T) {
	t.Run("Kubernetes", func(t *testing.T) {
		contract.RunFeatureGateSource(t, func(t *testing.T) contract.FeatureGateSourceFixture {
			return contract.FeatureGateSourceFixture{Source: newSource(t), Component: "kube-apiserver", Resolved: domain.ResolvedSource{Commit: kubeCommit}}
		})
	})
	t.Run("Etcd", func(t *testing.T) {
		contract.RunFeatureGateSource(t, func(t *testing.T) contract.FeatureGateSourceFixture {
			return contract.FeatureGateSourceFixture{Source: newSource(t), Component: "etcd", Resolved: domain.ResolvedSource{Commit: etcdCommit}}
		})
	})
}

func TestListKubernetes(t *testing.T) {
	gates, err := newSource(t).List(t.Context(), "kube-scheduler", domain.ResolvedSource{Commit: kubeCommit})
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.FeatureGate{
		{Name: "SampleBeta", Default: true, Stage: domain.StageBeta, KEP: &domain.KEP{Number: 4006, URL: "https://kep.k8s.io/4006"},
			Definition: domain.Position{File: "pkg/features/kube_features.go", Line: 14, Column: 2}},
		{Name: "RuntimeClassInImageCriApi", Default: false, Stage: domain.StageAlpha,
			Definition: domain.Position{File: "pkg/features/kube_features.go", Line: 17, Column: 2}},
		// genericfeatures.SampleGeneric は、別のファイルの const の位置。
		{Name: "SampleGeneric", Default: true, Stage: domain.StageGA, LockToDefault: true,
			KEP:        &domain.KEP{Number: 1111, URL: "https://github.com/kubernetes/enhancements/issues/1111"},
			Definition: domain.Position{File: "staging/src/k8s.io/apiserver/pkg/features/kube_features.go", Line: 5, Column: 2}},
		{Name: "SampleDeprecated", Default: true, Stage: domain.StageDeprecated,
			Definition: domain.Position{File: "staging/src/k8s.io/apiserver/pkg/features/kube_features.go", Line: 6, Column: 2}},
	}
	if !reflect.DeepEqual(gates, want) {
		t.Errorf("List =\n%+v\nwant\n%+v", gates, want)
	}
}

func TestListEtcd(t *testing.T) {
	gates, err := newSource(t).List(t.Context(), "etcd", domain.ResolvedSource{Commit: etcdCommit})
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.FeatureGate{
		{Name: "StopGRPCServiceOnDefrag", Default: false, Stage: domain.StageAlpha, Definition: domain.Position{File: "server/features/etcd_features.go", Line: 6, Column: 2}},
		{Name: "TxnModeWriteWithSharedBuffer", Default: true, Stage: domain.StageBeta, Definition: domain.Position{File: "server/features/etcd_features.go", Line: 7, Column: 2}},
	}
	if !reflect.DeepEqual(gates, want) {
		t.Errorf("List = %+v, want %+v", gates, want)
	}
}

// 名前の const が渡したファイルにないときは、表の項目のキーの位置を定義の位置にする。
func TestDefinitionWithoutConst(t *testing.T) {
	gates, err := source.Parse(domain.KubeVersion{}, source.File{Path: "a/features.go", Body: []byte(`package features

var m = map[featuregate.Feature]featuregate.FeatureSpec{
	other.Unknown: {Default: true, PreRelease: featuregate.Beta},
}
`)})
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.FeatureGate{{Name: "Unknown", Default: true, Stage: domain.StageBeta, Definition: domain.Position{File: "a/features.go", Line: 4, Column: 2}}}
	if !reflect.DeepEqual(gates, want) {
		t.Errorf("Parse = %+v, want %+v", gates, want)
	}
}

// compatFeatures は、v1.38.0 の pkg/features/kube_features.go の DRANodeAllocatableResources を縮めた形。
const compatFeatures = `package features

var m = map[featuregate.Feature]featuregate.VersionedSpecs{
	SampleCompat: {
		{Version: version.MustParse("1.36"), Default: false, PreRelease: featuregate.Alpha},
		{Version: version.MustParse("1.38"), Default: false, PreRelease: featuregate.Beta},
		{Version: version.MustParse("1.38"), Default: true, PreRelease: featuregate.Beta, MinCompatibilityVersion: version.MustParse("1.38")},
	},
}
`

// MinCompatibilityVersion のある項目は、参照先のバージョンの1つ前のマイナーバージョンがそれ以上のときだけ使う。
func TestMinCompatibilityVersion(t *testing.T) {
	const base = "staging/src/k8s.io/component-base/version/base.go"
	for version, want := range map[string]bool{"1.38": false, "1.39": true} {
		s, err := source.New(files{kubeCommit: {
			"pkg/features/kube_features.go": compatFeatures,
			base:                            "package version\n\nconst (\n\tDefaultKubeBinaryVersion = \"" + version + "\"\n)\n",
		}}, sourceversion.KubeVersionRules)
		if err != nil {
			t.Fatal(err)
		}
		g, err := s.Get(t.Context(), "SampleCompat", domain.ResolvedSource{Commit: kubeCommit})
		if err != nil {
			t.Fatal(err)
		}
		if g.Default != want || g.Stage != domain.StageBeta {
			t.Errorf("SampleCompat at %s = %s default=%t, want beta default=%t", version, g.Stage, g.Default, want)
		}
	}

	// バージョンの読み方が動かしたまま変わったら、同じコミットでも読み直す。
	rules := func(pattern string) domain.KubeVersionRules {
		return domain.KubeVersionRules{{Name: "a", Reader: domain.KubeVersionFileText, Path: "versions.txt", Pattern: regexp.MustCompile(pattern)}}
	}
	current := rules(`old=(.+)`)
	reloaded, err := source.New(files{kubeCommit: {
		"pkg/features/kube_features.go": compatFeatures, "versions.txt": "old=1.38\nnew=1.39\n",
	}}, func() domain.KubeVersionRules { return current })
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []bool{false, true} {
		if g, err := reloaded.Get(t.Context(), "SampleCompat", domain.ResolvedSource{Commit: kubeCommit}); err != nil || g.Default != want {
			t.Errorf("SampleCompat with the rules %v = %t, %v, want %t", current, g.Default, err, want)
		}
		current = rules(`new=(.+)`)
	}

	// バージョンが分からなければ、どちらのデフォルトの値とも決めずにエラーにする。
	unknown, err := source.New(files{kubeCommit: {"pkg/features/kube_features.go": compatFeatures}}, sourceversion.KubeVersionRules)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := unknown.List(t.Context(), "kube-apiserver", domain.ResolvedSource{Commit: kubeCommit}); err == nil {
		t.Error("List without the Kubernetes version returned no error")
	}
}

func TestErrors(t *testing.T) {
	s := newSource(t)
	if _, err := s.List(t.Context(), "kube-apiserver", domain.ResolvedSource{Commit: "3333333333333333333333333333333333333333"}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("List on a source without feature gate files: %v, want ErrNotFound", err)
	}
	if _, err := s.List(t.Context(), "", domain.ResolvedSource{Commit: kubeCommit}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("List with an empty component: %v, want ErrInvalidArgument", err)
	}
	if _, err := s.Get(t.Context(), "SampleBeta", domain.ResolvedSource{}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Get without a commit: %v, want ErrInvalidArgument", err)
	}
	if _, err := source.New(nil, sourceversion.KubeVersionRules); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("New without a browser: %v, want ErrInvalidArgument", err)
	}
	if _, err := source.New(repo, nil); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("New without version rules: %v, want ErrInvalidArgument", err)
	}
	broken := files{kubeCommit: {"pkg/features/kube_features.go": `package features
var m = map[featuregate.Feature]featuregate.FeatureSpec{X: {Default: compute(), PreRelease: featuregate.Alpha}}
`}}
	b, err := source.New(broken, sourceversion.KubeVersionRules)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.List(t.Context(), "kube-apiserver", domain.ResolvedSource{Commit: kubeCommit}); err == nil {
		t.Error("List on a definition it cannot read returned no error")
	}
}
