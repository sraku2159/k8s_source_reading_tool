package usecase

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// FlagSetting は、詳細ページに並べる設定値の1つ（要件の「設定値ごとに、値、デフォルト値、説明を表示します」と
// 「各コンポーネントが起動時に読み込んだ設定値を確認できます」）。
type FlagSetting struct {
	// Doc は参照先の --help から読んだ名前、型、デフォルト値、説明。
	Doc domain.FlagDoc
	// Value は、最後のビルドに使った設定値で指定した値。指定していなければ nil（デフォルト値で動く）。
	Value *string
	// Loaded は、起動時に読み込んだ値。読み込んだ値が分からなければ nil。
	Loaded *string
}

// FeatureGateSetting は、詳細ページに並べる feature gate の1つ（要件の「各コンポーネントの feature gate を、
// 有効かどうか、参照先でのデフォルト値、段階とともに表示します」）。
type FeatureGateSetting struct {
	// Gate の Definition は、書き換えのバージョンを重ねてビルドしていればバージョンの中身の行（読む画面はバージョンの中身でファイルを開く
	// ため。LineDetails.FeatureGates と同じ）。バージョンで消した行ならゼロ値（分からない）。WithSettingsEdits を渡して
	// いなければ、参照先のコミットの行のまま。
	Gate domain.FeatureGate
	// Enabled は、最後のビルドに使った設定値で指定した値。指定していなければ nil（デフォルト値で動く）。
	Enabled *bool
	// Loaded は、起動時に読み込んだ値。分からなければ nil。
	Loaded *bool
}

// ComponentSettingsView は、コンポーネントの設定値と feature gate を、参照先での説明と、指定した値と、
// 起動時に読み込んだ値を合わせて返す。
type ComponentSettingsView struct {
	cluster SettingsSource
	catalog port.ComponentCatalog
	flags   port.FlagDocSource
	gates   port.FeatureGateSource
	loaded  LoadedSettingsSource
	// browser と edits は、feature gate の定義の位置を書き換えたバージョンの行に移すときに使う（WithSettingsEdits）。
	// どちらかが nil なら移さない。
	browser port.SourceBrowser
	edits   port.SourceEdits
}

// ComponentSettingsOption は、NewComponentSettingsView に渡す任意の設定。
type ComponentSettingsOption func(*ComponentSettingsView)

// WithSettingsEdits は、参照先のソースと書き換えのバージョンの保存先を渡す（LineDetails の WithLineDetailsEdits と同じ
// 保存先を渡す）。渡せば、feature gate の定義の位置を、最後のビルドに重ねたバージョンの中身の行に移す。
func WithSettingsEdits(browser port.SourceBrowser, edits port.SourceEdits) ComponentSettingsOption {
	return func(v *ComponentSettingsView) {
		v.browser = browser
		v.edits = edits
	}
}

// SettingsSource は、最後のビルドのソースと、最後のビルドに使った設定値。*Cluster が満たす。
type SettingsSource interface {
	Sources() []ComponentSource
	ComponentSettings(name domain.ComponentName) domain.Settings
}

// LoadedSettingsSource は、起動時に読み込んだ設定値（port.ProcessSupervisor の一部）。
type LoadedSettingsSource interface {
	LoadedSettings(ctx context.Context, name domain.ComponentName) (domain.Settings, error)
}

var _ SettingsSource = (*Cluster)(nil)

// NewComponentSettingsView は ComponentSettingsView を返す。入力に欠けがあれば error を返す。
func NewComponentSettingsView(cluster SettingsSource, catalog port.ComponentCatalog, flags port.FlagDocSource, gates port.FeatureGateSource, loaded LoadedSettingsSource, opts ...ComponentSettingsOption) (*ComponentSettingsView, error) {
	if cluster == nil || catalog == nil || flags == nil || gates == nil || loaded == nil {
		return nil, errors.New("component settings view: cluster, catalog, flags, gates and loaded are required")
	}
	v := &ComponentSettingsView{cluster: cluster, catalog: catalog, flags: flags, gates: gates, loaded: loaded}
	for _, o := range opts {
		o(v)
	}
	return v, nil
}

// ComponentSettingsReport は、1つのコンポーネントの設定値と feature gate の一覧。
type ComponentSettingsReport struct {
	// Flags は、参照先の --help の順に並べた設定値。
	Flags []FlagSetting
	// FeatureGates は、名前の順に並べた feature gate。
	FeatureGates []FeatureGateSetting
	// Running は、コンポーネントが動いていて、起動時に読み込んだ値が分かったかどうか。false なら、
	// どの行の Loaded も nil。
	Running bool
	// LongPauseFlags は、Delve のブレークポイントで長く止めたいときに入れる設定値
	// （domain.LeaderElection.LongPauseFlags のうち、Flags にある名前だけ）。なければ nil。
	LongPauseFlags map[string]string
}

// Get は、name の設定値と feature gate を返す。まだビルドしていなければ domain.ErrNotReady を返す
// （説明は参照先から読むため）。動いていなければ、起動時に読み込んだ値を空にして返す（止まっているときも
// 一覧は見られるように）。
func (v *ComponentSettingsView) Get(ctx context.Context, name domain.ComponentName) (ComponentSettingsReport, error) {
	build, err := v.source(name)
	if err != nil {
		return ComponentSettingsReport{}, err
	}
	src := build.Resolved
	docs, err := v.flags.Flags(ctx, name, src)
	if err != nil {
		return ComponentSettingsReport{}, fmt.Errorf("flags of %s: %w", name, err)
	}
	gates, err := v.gates.List(ctx, name, src)
	if err != nil {
		return ComponentSettingsReport{}, fmt.Errorf("feature gates of %s: %w", name, err)
	}
	if gates, err = v.forwardDefinitions(ctx, build, gates); err != nil {
		return ComponentSettingsReport{}, fmt.Errorf("feature gates of %s: %w", name, err)
	}
	loaded, running, err := v.loadedSettings(ctx, name)
	if err != nil {
		return ComponentSettingsReport{}, err
	}
	def, err := v.catalog.Get(ctx, name)
	if err != nil {
		return ComponentSettingsReport{}, fmt.Errorf("settings of %s: %w", name, err)
	}
	configured := v.cluster.ComponentSettings(name)
	return ComponentSettingsReport{
		Flags:          flagSettings(docs, configured, loaded),
		FeatureGates:   featureGateSettings(gates, configured, loaded),
		Running:        running,
		LongPauseFlags: longPauseFlags(def.LeaderElection, docs),
	}, nil
}

// longPauseFlags は、le の長く止めるときの設定値のうち、参照先の --help にある名前だけを返す（ない名前は、
// 設定のページで入れられないため）。leader election に加わらないか、1つも残らなければ nil。
func longPauseFlags(le *domain.LeaderElection, docs []domain.FlagDoc) map[string]string {
	if le == nil {
		return nil
	}
	var out map[string]string
	for _, d := range docs {
		if v, ok := le.LongPauseFlags[d.Name]; ok {
			if out == nil {
				out = map[string]string{}
			}
			out[d.Name] = v
		}
	}
	return out
}

func (v *ComponentSettingsView) source(name domain.ComponentName) (domain.BuildSource, error) {
	sources := v.cluster.Sources()
	i := slices.IndexFunc(sources, func(s ComponentSource) bool { return s.Component == name })
	if i < 0 {
		return domain.BuildSource{}, fmt.Errorf("settings of %s: the component has not been built yet: %w", name, domain.ErrNotReady)
	}
	return sources[i].Source.Build, nil
}

// forwardDefinitions は、gates の定義の位置を、build に重ねた書き換えのバージョンの中身の行に移した並びを返す（gates は
// 書き換えない）。WithSettingsEdits を渡していないか、バージョンを重ねていなければ gates をそのまま返す。バージョンで消した行の
// 定義はゼロ値（分からない）にする。
func (v *ComponentSettingsView) forwardDefinitions(ctx context.Context, build domain.BuildSource, gates []domain.FeatureGate) ([]domain.FeatureGate, error) {
	if v.browser == nil {
		return gates, nil
	}
	ver, err := editVersionOf(ctx, v.edits, build)
	if err != nil {
		return nil, err
	}
	if len(ver.Files) == 0 {
		return gates, nil
	}
	// 定義は features.go などの数ファイルに集まるので、ファイルごとの LineMap を1回だけ作る。
	lines := editedLineMaps{browser: v.browser, src: build.Resolved, ver: ver}
	out := make([]domain.FeatureGate, len(gates))
	for i, g := range gates {
		out[i] = g
		if g.Definition == (domain.Position{}) {
			continue
		}
		def, _, err := lines.forwardPosition(ctx, g.Definition)
		if err != nil {
			return nil, fmt.Errorf("definition of feature gate %s: %w", g.Name, err)
		}
		out[i].Definition = def
	}
	return out, nil
}

// loadedSettings は、起動時に読み込んだ値と、動いているかどうかを返す。動いていない（domain.ErrNotReady）なら
// 空の値と false を返す。それ以外の失敗は error で返す。
func (v *ComponentSettingsView) loadedSettings(ctx context.Context, name domain.ComponentName) (domain.Settings, bool, error) {
	loaded, err := v.loaded.LoadedSettings(ctx, name)
	switch {
	case errors.Is(err, domain.ErrNotReady):
		return domain.Settings{}, false, nil
	case err != nil:
		return domain.Settings{}, false, fmt.Errorf("loaded settings of %s: %w", name, err)
	}
	return loaded, true, nil
}

// flagSettings は、説明の並びに、指定した値と読み込んだ値を重ねる。
func flagSettings(docs []domain.FlagDoc, configured, loaded domain.Settings) []FlagSetting {
	out := make([]FlagSetting, len(docs))
	for i, d := range docs {
		out[i] = FlagSetting{Doc: d, Value: lookup(configured.Flags, d.Name), Loaded: lookup(loaded.Flags, d.Name)}
	}
	return out
}

// featureGateSettings は、feature gate の並びを名前の順にし、指定した値と読み込んだ値を重ねる。
func featureGateSettings(gates []domain.FeatureGate, configured, loaded domain.Settings) []FeatureGateSetting {
	sorted := slices.SortedFunc(slices.Values(gates), func(a, b domain.FeatureGate) int {
		return cmp.Compare(a.Name, b.Name)
	})
	out := make([]FeatureGateSetting, len(sorted))
	for i, g := range sorted {
		out[i] = FeatureGateSetting{Gate: g, Enabled: lookup(configured.FeatureGates, g.Name), Loaded: lookup(loaded.FeatureGates, g.Name)}
	}
	return out
}

func lookup[V any](m map[string]V, key string) *V {
	v, ok := m[key]
	if !ok {
		return nil
	}
	return &v
}
