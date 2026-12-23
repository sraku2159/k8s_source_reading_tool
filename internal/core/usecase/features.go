package usecase

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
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

// 定義とこのパッケージの処理だけで決まる候補。ビルド、Delve、gopls、公式ドキュメントのように表を持つ機能の候補は、その表を
// 持つ外側のパッケージが返す。

func onlyCandidate(f domain.Feature, id string, use domain.FeatureUse, when ...domain.Condition) domain.FeatureCandidates {
	return domain.FeatureCandidates{Feature: f, Candidates: []domain.Candidate[domain.FeatureUse]{{ID: id, When: when, Value: use}}}
}

func isPresent(k domain.FactKey) domain.Condition {
	return domain.Condition{Fact: k, Op: domain.OpPresent}
}

// StartCandidates は、定義 def の引数で起動する候補を返す。条件は、引数の起動オプションがすべて --help にあること。
func StartCandidates(def domain.ComponentDefinition) domain.FeatureCandidates {
	flags := argFlags(def.Args)
	when := []domain.Condition{isPresent(domain.FactGoVersion)}
	for _, f := range flags {
		when = append(when, isPresent(domain.NewFactKey(domain.FactFlag, f)))
	}
	return onlyCandidate(domain.FeatureStart, "definition-args",
		domain.FeatureUse{Description: fmt.Sprintf("定義に書いた %d 個の起動オプションを渡します。「合わせて起動」では、バイナリが受け取らないものを外してから渡します。", len(flags))}, when...)
}

// argFlags は、起動の引数のひな形 args にある起動オプションの名前（先頭の -- を含む）を、重ならないように返す。
func argFlags(args []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, a := range args {
		name, _, _ := strings.Cut(a, "=")
		if strings.HasPrefix(name, "--") && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

// ReadyCandidates は、定義 def の URL で準備を確かめる候補を返す。どの URL が答えるかは、起動して試すまで分からない
// （0036 の案C）ので、条件はビルドしてあることと、待ち受けるポートの起動オプションがあることだけにする。その起動オプションが
// なくても、別のポートの予備の URL があれば使える。
func ReadyCandidates(def domain.ComponentDefinition) domain.FeatureCandidates {
	if def.ReadyURL == "" {
		return domain.FeatureCandidates{Feature: domain.FeatureReady, NotApplicable: true}
	}
	use := domain.FeatureUse{Description: def.ReadyURL + " に聞きます。"}
	if len(def.ReadyFallbackURLs) > 0 {
		use.Description += "404 か 403 を返すか、接続を拒否したら、続けて " + strings.Join(def.ReadyFallbackURLs, "、") + " に聞きます。"
	}
	built := isPresent(domain.FactGoVersion)
	const securePort = "--secure-port"
	if !slices.Contains(argFlags(def.Args), securePort) {
		return onlyCandidate(domain.FeatureReady, "http-get", use, built)
	}
	secure := domain.NewFactKey(domain.FactFlag, securePort)
	out := onlyCandidate(domain.FeatureReady, "http-get", use, built, isPresent(secure))
	if others := urlsOnOtherPorts(def.ReadyURL, def.ReadyFallbackURLs); len(others) > 0 {
		out.Candidates = append(out.Candidates, domain.Candidate[domain.FeatureUse]{
			ID:   "http-get-other-port",
			When: []domain.Condition{built, {Fact: secure, Op: domain.OpAbsent}},
			Value: domain.FeatureUse{Description: fmt.Sprintf("このバージョンには %s がなく、%s では待ち受けないので、%s に聞きます。",
				securePort, def.ReadyURL, strings.Join(others, "、"))},
		})
	}
	return out
}

// urlsOnOtherPorts は、urls のうち、ready と違うポートのものを返す。
func urlsOnOtherPorts(ready string, urls []string) []string {
	port := func(raw string) string {
		u, err := url.Parse(raw)
		if err != nil {
			return ""
		}
		return u.Port()
	}
	var out []string
	for _, u := range urls {
		if port(u) != port(ready) {
			out = append(out, u)
		}
	}
	return out
}

// ProbeCandidates は、観測する箇所を置く候補を返す。1つでも置ければ使え、置けなかったものは足りない事実に出す。probes は、
// コンポーネントの観測する箇所の定義。その式が読む runtime.curg の項目（domain.GoroutineFacts）がバイナリになければ、記録は
// できるがその値を取り出さないので（domain.FitProbes）、これも足りない事実に出す。
func ProbeCandidates(probes []domain.Probe) domain.FeatureCandidates {
	wants := []domain.Condition{{Fact: domain.FactProbesUnplaced, Op: domain.OpAbsent}}
	for _, k := range domain.GoroutineFacts(probes) {
		wants = append(wants, isPresent(k))
	}
	return onlyCandidate(domain.FeatureProbes, "source-check", domain.FeatureUse{
		Description: "参照先のソースにある関数と行にだけ付けます。",
		Wants:       wants,
	}, isPresent(domain.FactProbesPlaced))
}

// UsageCandidates は、公式ドキュメントの読み方 docs（ブランチは表の書き方のまま出す）で docs を探す候補を返す。
func UsageCandidates(docs domain.DocsFormat) domain.FeatureCandidates {
	layouts := make([]string, len(docs.Layouts))
	for i, l := range docs.Layouts {
		layouts[i] = fmt.Sprintf("%s（%s の書き方）", l.PagesDir, l.Syntax)
	}
	return onlyCandidate(domain.FeatureUsage, "website", domain.FeatureUse{
		Description: "公式ドキュメントのブランチ " + strings.Join(docs.Branches, "、") + " を順に探します。ページは " +
			strings.Join(layouts, "、") + "の順に探し、先に見つかったほうを読みます。",
	}, isPresent(domain.FactKubeVersion))
}

// SubmitCandidates は、コンポーネント name にオブジェクトを送る候補を返す。送る先は KindComponent だけ。送信のページのテンプレートと
// 項目の説明は OpenAPI の文書から作るので（objecttypesource/kubernetes）、読める文書の形ごとに候補を分ける。
func SubmitCandidates(name domain.ComponentName) domain.FeatureCandidates {
	if name != KindComponent {
		return domain.FeatureCandidates{Feature: domain.FeatureSubmit, NotApplicable: true}
	}
	discovery := isPresent(domain.NewFactKey(domain.FactAPI, "v1"))
	const kinds = "動いているクラスタの discovery で、送れるオブジェクトの種類を調べます。"
	return domain.FeatureCandidates{Feature: domain.FeatureSubmit, Candidates: []domain.Candidate[domain.FeatureUse]{
		{ID: "openapi-v3", When: []domain.Condition{discovery, isPresent(domain.NewFactKey(domain.FactOpenAPI, "v3"))},
			Value: domain.FeatureUse{Description: kinds + "テンプレートと項目の説明は /openapi/v3 から作り、なければ /openapi/v2 から作ります。"}},
		{ID: "openapi-v2", When: []domain.Condition{discovery, isPresent(domain.NewFactKey(domain.FactOpenAPI, "v2"))},
			Value: domain.FeatureUse{Description: kinds + "このクラスタには /openapi/v3 がないので、テンプレートと項目の説明は /openapi/v2 から作ります。"}},
		{ID: "swagger-json", When: []domain.Condition{discovery, isPresent(domain.NewFactKey(domain.FactOpenAPI, "swagger.json"))},
			Value: domain.FeatureUse{Description: kinds + "このクラスタには /openapi/v3 も /openapi/v2 もないので、テンプレートと項目の説明は /swagger.json から作ります。"}},
	}}
}
