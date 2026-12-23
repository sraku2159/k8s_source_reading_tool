package usecase

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// SelectedSourceLister は、コンポーネントごとの、最後に選んだソースと、最後に成功したビルドのソース。*Cluster が満たす。
type SelectedSourceLister interface {
	SourceLister
	SelectedSources() []ComponentSource
}

var _ SelectedSourceLister = (*Cluster)(nil)

// ComponentFeatures は、1つのコンポーネントで使える機能の一覧。
type ComponentFeatures struct {
	Component domain.ComponentName
	// Source は、一覧を決めた参照先。まだ起動していなければゼロ値。
	Source domain.PreparedSource
	// Features は、機能ごとの結果。domain.Features の順。
	Features []domain.FeatureStatus
}

// FeatureView は、選んだ参照先で使える機能の一覧（docs/decisions/0036-dynamic-capabilities.md の「画面に出す一覧」、#844）を
// 返す。事実を集める所だけが I/O を持ち、使えるかは domain.FeatureCandidates.Decide が事実だけから決める。
type FeatureView struct {
	cfg FeatureViewConfig
}

// FeatureViewConfig は FeatureView の入力。すべて必須。
type FeatureViewConfig struct {
	Sources SelectedSourceLister
	Catalog port.ComponentCatalog
	Facts   *FactCollector
	// Candidates は、コンポーネントの定義から、機能ごとの使い方の候補を返す。呼ぶたびに、いまの定義で答える。
	Candidates func(domain.ComponentDefinition) []domain.FeatureCandidates
}

// NewFeatureView は FeatureView を返す。入力に欠けがあれば error を返す。
func NewFeatureView(cfg FeatureViewConfig) (*FeatureView, error) {
	if cfg.Sources == nil || cfg.Catalog == nil || cfg.Facts == nil || cfg.Candidates == nil {
		return nil, errors.New("feature view: Sources, Catalog, Facts and Candidates are required")
	}
	return &FeatureView{cfg: cfg}, nil
}

// notStarted は、参照先をまだ選んでいないときの、事実が分からない理由。
const notStarted = "クラスタをまだ起動していないので、参照先が決まっていません"

// otherCluster は、選んだ参照先をまだビルドしていないときの、クラスタの API の事実が分からない理由。前のクラスタが動いて
// いることがあり、その答えは選んだ参照先のものではない。
const otherCluster = "選んだ参照先をまだビルドしていません（動いているクラスタがあれば、前の参照先のものです）"

// List は、すべてのコンポーネントの一覧を、定義の順に返す。調べられなかった事実は、その機能の「足りない事実」に理由と一緒に
// 出し、error にはしない。error を返すのは、定義を読めないときと ctx が終わったとき。
func (v *FeatureView) List(ctx context.Context) ([]ComponentFeatures, error) {
	defs, err := v.cfg.Catalog.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("feature view: %w", err)
	}
	selected := map[domain.ComponentName]domain.PreparedSource{}
	for _, s := range v.cfg.Sources.SelectedSources() {
		selected[s.Component] = s.Source
	}
	out := make([]ComponentFeatures, len(defs))
	errs := make([]error, len(defs))
	// --help の実行などをコンポーネントごとに待つので、並べて集める。
	var wg sync.WaitGroup
	for i, def := range defs {
		wg.Go(func() {
			src, ok := selected[def.Name]
			out[i], errs[i] = v.component(ctx, def, src, ok)
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, fmt.Errorf("feature view: %w", err)
	}
	return out, nil
}

func (v *FeatureView) component(ctx context.Context, def domain.ComponentDefinition, src domain.PreparedSource, selected bool) (ComponentFeatures, error) {
	candidates := v.cfg.Candidates(def)
	var keys []domain.FactKey
	for _, c := range candidates {
		keys = append(keys, c.FactKeys()...)
	}
	facts := unknownFacts(keys, notStarted)
	if selected {
		var ofCluster, rest []domain.FactKey
		for _, k := range keys {
			if ofRunningCluster(k) && !v.built(def.Name, src) {
				ofCluster = append(ofCluster, k)
				continue
			}
			rest = append(rest, k)
		}
		collected, err := v.cfg.Facts.Collect(ctx, domain.FactTarget{Component: def.Name, Source: src.Build.Resolved}, rest)
		if err != nil {
			return ComponentFeatures{}, err
		}
		facts = collected.Merge(unknownFacts(ofCluster, otherCluster))
	}
	return ComponentFeatures{Component: def.Name, Source: src, Features: decideFeatures(candidates, facts)}, nil
}

// ofRunningCluster は、事実 k を、選んだ参照先のソースやバイナリでなく、動いているクラスタに聞くことを返す。
func ofRunningCluster(k domain.FactKey) bool {
	kind, _ := k.Split()
	return kind == domain.FactAPI || kind == domain.FactOpenAPI
}

// built は、name を最後にビルドした参照先が、選んだ参照先 src と同じことを返す。
func (v *FeatureView) built(name domain.ComponentName, src domain.PreparedSource) bool {
	last, err := lastBuild(v.cfg.Sources, name)
	return err == nil && last.Resolved.Commit == src.Build.Resolved.Commit
}

// decideFeatures は、候補のない機能も含めて、すべての機能を domain.Features の順に決める。
func decideFeatures(candidates []domain.FeatureCandidates, facts domain.Facts) []domain.FeatureStatus {
	byFeature := make(map[domain.Feature]domain.FeatureCandidates, len(candidates))
	for _, c := range candidates {
		byFeature[c.Feature] = c
	}
	features := domain.Features()
	out := make([]domain.FeatureStatus, len(features))
	for i, f := range features {
		c := byFeature[f]
		c.Feature = f
		out[i] = c.Decide(facts)
	}
	return out
}
