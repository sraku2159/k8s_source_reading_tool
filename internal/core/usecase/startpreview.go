package usecase

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// StartPreviewer は、起動すると何が起きるかの見込みを、起動しないで返す（docs/decisions/0036-dynamic-capabilities.md の
// 「画面の流れ」の2、#842）。すぐに答えるため、ソースの取り出しもネットワークの読み取りもせず、覚えている値と手元のソースだけ
// から決める。
// 決まらないことは、決まらないと返す。
type StartPreviewer struct {
	cfg StartPreviewConfig
}

// StartPreviewConfig は StartPreviewer の入力。LocalDependency と LocalGo のほかは必須。
type StartPreviewConfig struct {
	// Cluster は、最後の起動とビルドのソースと、いまの状態。*Cluster が満たす。
	Cluster interface {
		LastBuilt(name domain.ComponentName) (domain.BuildSource, bool)
		Sources() []ComponentSource
		LastStarted() LastStart
		ComponentSettings(name domain.ComponentName) domain.Settings
		Status(ctx context.Context) ([]ComponentStateEvent, error)
	}
	Catalog port.ComponentCatalog
	Sources port.SourceCatalog
	Data    port.DataVersions
	// LocalDependency は、依存元の参照先 from の依存の情報から、規則 rule の依存のバージョンを、手元にあるソースだけで読む。
	// ネットワークは読まず、手元になければエラーを返す。nil なら、前の起動で読んだものだけを使う。
	LocalDependency func(ctx context.Context, rule domain.DependencyRule, from domain.SourceSpec) (domain.DependencyVersion, error)
	// LocalGo は、参照先 spec のビルドに使う Go を、手元にあるソースだけで決める。ネットワークは読まず、ソースが
	// 手元になければ domain.ErrNotFound を、手元にあっても決められなければほかのエラーを返す。nil なら、Go はどれも決まらず、ソースが
	// 手元にあるかも分からないとする。
	LocalGo func(ctx context.Context, spec domain.SourceSpec) (domain.GoChoice, error)
}

// StartPreview は、起動すると何が起きるかの見込み。
type StartPreview struct {
	// Components は、コンポーネントごとの見込み。定義の順。
	Components []ComponentPreview
	// Data は、残っているデータの扱い。データのあるコンポーネントだけを、定義の順に並べる。
	Data []DataPreview
}

// ComponentPreview は、コンポーネント1つの見込み。
type ComponentPreview struct {
	Component domain.ComponentName
	// Planned は、起動に使う参照先の指定。
	Planned domain.PlannedReference
	// Previous は、最後に成功したビルドの参照先の指定。バックエンドを起動し直したあとで、まだビルドしていなければ、前のバックエンドが
	// 最後に起動したもの。どちらもなければ nil。
	Previous *domain.SourceSpec
	Build    domain.BuildOutlook
	Reason   domain.BuildReason
	// Go は、Planned のビルドに使う Go。Planned が決まらないか、そのソースが手元になければ nil。
	Go *domain.GoChoice
	// NotLocal は、Planned のソースが手元になく、起動のときにリポジトリ（GitHub など）から取り出すこと。つながらなければ起動できない。
	NotLocal bool
	// Running は、いまプロセスがあり、止めてから起動し直すこと。
	Running bool
	// Settings は、変えてある設定値。StartSpec.ResetSettings で戻さなければ、参照先を変えても、このまま起動に使う。Planned が
	// 受け取る値かは分からない。バイナリはまだなく、あっても、--help は値を確かめない起動オプションが多いため
	// （docs/decisions/0036-dynamic-capabilities.md の「変えた設定値を持ち越すとき」）。
	Settings domain.Settings
}

// DataPreview は、コンポーネント1つに残っているデータの扱い。
type DataPreview struct {
	Component domain.ComponentName
	// Incomplete は、バージョンを残さずに書かれたデータがあること（domain.DataHistory.Incomplete）。
	Incomplete bool
	// Sources は、データに書いたソースごとの、書いたバージョンと開くバージョンの前後。最初に書いた順。
	Sources []DataSourcePreview
}

// DataSourcePreview は、データに書いたソース1つの、書いたバージョンと開くバージョンの前後。
type DataSourcePreview struct {
	Source domain.SourceName
	// Newest は、書いたもののうちいちばん新しいもの（domain.CompareData）。
	Newest domain.DataWriter
	// Planned は、これからそのデータを開く参照先の指定。
	Planned domain.PlannedReference
	Order   domain.DataOrder
}

// NewStartPreviewer は StartPreviewer を返す。入力に欠けがあれば error を返す。
func NewStartPreviewer(cfg StartPreviewConfig) (*StartPreviewer, error) {
	if cfg.Cluster == nil || cfg.Catalog == nil || cfg.Sources == nil || cfg.Data == nil {
		return nil, errors.New("start preview: Cluster, Catalog, Sources and Data are required")
	}
	return &StartPreviewer{cfg: cfg}, nil
}

// Preview は、pins を指定して起動したときの見込みを返す。定義にないソースかコンポーネントの指定には domain.ErrNotFound を返す。
func (p *StartPreviewer) Preview(ctx context.Context, pins domain.SourcePins) (StartPreview, error) {
	fail := func(err error) (StartPreview, error) { return StartPreview{}, fmt.Errorf("start preview: %w", err) }
	defs, err := p.cfg.Catalog.List(ctx)
	if err != nil {
		return fail(err)
	}
	sources, err := p.cfg.Sources.Sources(ctx)
	if err != nil {
		return fail(err)
	}
	if err := checkPins(pins, defs, sources); err != nil {
		return fail(err)
	}
	states, err := p.cfg.Cluster.Status(ctx)
	if err != nil {
		return fail(err)
	}
	for _, s := range states {
		if s.StateError != "" {
			return fail(errors.New(s.StateError)) // 動いているかと最後のビルドが分からないと、見込みを間違える。
		}
	}
	last := p.cfg.Cluster.Sources()
	planned := plannedReferences(defs, sources, pins, func(name domain.ComponentName, rule domain.DependencyRule, from domain.SourceSpec) domain.PlannedReference {
		return p.followed(ctx, name, rule, from, last)
	})
	goOf := p.localGo(ctx)
	var out StartPreview
	for _, def := range defs {
		component := p.component(def.Name, planned[def.Name], states)
		component.Go, component.NotLocal = goOf(planned[def.Name])
		out.Components = append(out.Components, component)
		history, err := p.cfg.Data.DataHistory(ctx, def.Name)
		if err != nil {
			return fail(fmt.Errorf("data of %s: %w", def.Name, err))
		}
		if history.Present {
			out.Data = append(out.Data, previewData(def.Name, history, defs, planned))
		}
	}
	return out, nil
}

// checkPins は、pins が指すソースとコンポーネントが定義にあることを確かめる。
func checkPins(pins domain.SourcePins, defs []domain.ComponentDefinition, sources []domain.SourceDefinition) error {
	for name := range pins.Sources {
		if !slices.ContainsFunc(sources, func(s domain.SourceDefinition) bool { return s.Name == name }) {
			return fmt.Errorf("reference for source %q: %w", name, domain.ErrNotFound)
		}
	}
	for name := range pins.Components {
		if !slices.ContainsFunc(defs, func(d domain.ComponentDefinition) bool { return d.Name == name }) {
			return fmt.Errorf("reference for component %q: %w", name, domain.ErrNotFound)
		}
	}
	return nil
}

// plannedReferences は、pins を指定して起動するときの、コンポーネントごとの参照先の指定を返す。依存の規則に従うものは、依存元の
// 参照先を followed に渡して決める。
func plannedReferences(defs []domain.ComponentDefinition, sources []domain.SourceDefinition, pins domain.SourcePins, followed func(domain.ComponentName, domain.DependencyRule, domain.SourceSpec) domain.PlannedReference) map[domain.ComponentName]domain.PlannedReference {
	byName := make(map[domain.SourceName]domain.SourceDefinition, len(sources))
	for _, s := range sources {
		byName[s.Name] = s
	}
	out := make(map[domain.ComponentName]domain.PlannedReference, len(defs))
	for _, def := range defs {
		source := byName[def.Source]
		if spec := plannedSpec(def, source, pins); spec != (domain.SourceSpec{}) {
			out[def.Name] = domain.PlannedReference{Spec: spec, Known: true}
		} else if source.Follow != nil {
			from := plannedSpec(domain.ComponentDefinition{Source: source.Follow.From}, byName[source.Follow.From], pins)
			out[def.Name] = followed(def.Name, *source.Follow, from)
		}
	}
	return out
}

// followed は、依存の規則 rule に従うコンポーネント name の参照先の指定。依存元の参照先 from が、前のビルドと同じコミットを
// 指すと分かれば、前に依存の情報から読んだものにする。そうでなくても、from の指すコミットが動かず、そのソースが手元にあれば、
// 依存の情報を読んで決める。
func (p *StartPreviewer) followed(ctx context.Context, name domain.ComponentName, rule domain.DependencyRule, from domain.SourceSpec, last []ComponentSource) domain.PlannedReference {
	if spec, ok := followedBefore(name, rule.From, from, last); ok {
		return domain.PlannedReference{Spec: spec, Known: true}
	}
	if p.cfg.LocalDependency == nil || !from.Fixed() {
		return domain.PlannedReference{}
	}
	v, err := p.cfg.LocalDependency(ctx, rule, from)
	if err != nil {
		// 手元にない（まだ取り出していないバージョンなど）。起動のときに取り出して読むので、決まらないとする。読めない
		// 理由がほかにあれば、起動の手順の失敗として出る。
		return domain.PlannedReference{}
	}
	return domain.PlannedReference{Spec: rule.Spec(v.Version), Known: true}
}

// followedBefore は、依存元 source の参照先 from が、前のビルド last と同じコミットを指すと分かるときに、name が前に依存の情報に
// 従って決めた参照先を返す。
func followedBefore(name domain.ComponentName, source domain.SourceName, from domain.SourceSpec, last []ComponentSource) (domain.SourceSpec, bool) {
	was, ok := lastSource(name, last)
	if !ok || was.Dependency == nil || was.Dependency.CheckError != "" {
		return domain.SourceSpec{}, false
	}
	same := slices.ContainsFunc(last, func(s ComponentSource) bool {
		r := s.Source.Build.Resolved
		same, known := from.PointsAt(r)
		return s.Source.Name == source && same && known && r.Commit == was.Dependency.FromCommit
	})
	return was.Dependency.Expected, same
}

// lastSource は、name の最後に成功したビルドのソースを返す。
func lastSource(name domain.ComponentName, last []ComponentSource) (domain.PreparedSource, bool) {
	i := slices.IndexFunc(last, func(s ComponentSource) bool { return s.Component == name })
	if i < 0 {
		return domain.PreparedSource{}, false
	}
	return last[i].Source, true
}

func (p *StartPreviewer) component(name domain.ComponentName, planned domain.PlannedReference, states []ComponentStateEvent) ComponentPreview {
	out := ComponentPreview{Component: name, Planned: planned, Settings: p.cfg.Cluster.ComponentSettings(name)}
	build := domain.LastBuild{}
	if i := slices.IndexFunc(states, func(e ComponentStateEvent) bool { return e.Component == string(name) }); i >= 0 {
		build.Phase = domain.BuildPhase(states[i].Build)
		switch domain.ComponentState(states[i].Process) {
		case domain.StateInitializing, domain.StateRunning, domain.StateShuttingDown:
			out.Running = true
		}
	}
	if src, ok := p.cfg.Cluster.LastBuilt(name); ok {
		build.Source = &src
		out.Previous = &src.Resolved.Spec
	} else if src, ok := lastSource(name, p.cfg.Cluster.LastStarted().Sources); ok {
		out.Previous = &src.Build.Resolved.Spec
	}
	out.Build, out.Reason = domain.OutlookBuild(planned, build)
	return out
}

// localGo は、参照先の指定から、ビルドに使う Go を手元のソースで決める関数を返す。決まらなければ nil を返す。notLocal は、
// ソースが手元にないこと。指すコミットが動くもの（ブランチと作業ツリー）は、手元にあっても決めない。複数のコンポーネントが同じ指定を
// 使うので、同じ指定は1回だけ読む。
func (p *StartPreviewer) localGo(ctx context.Context) func(domain.PlannedReference) (choice *domain.GoChoice, notLocal bool) {
	type answer struct {
		choice   *domain.GoChoice
		notLocal bool
	}
	read := map[domain.SourceSpec]answer{}
	return func(planned domain.PlannedReference) (*domain.GoChoice, bool) {
		if p.cfg.LocalGo == nil || !planned.Known || !planned.Spec.Fixed() {
			return nil, false
		}
		out, ok := read[planned.Spec]
		if !ok {
			if choice, err := p.cfg.LocalGo(ctx, planned.Spec); err == nil {
				out.choice = &choice
			} else {
				out.notLocal = errors.Is(err, domain.ErrNotFound)
			}
			read[planned.Spec] = out
		}
		return out.choice, out.notLocal
	}
}

// previewData は、コンポーネント name に残っているデータ h を、起動すると開くバージョンと比べる。同じソースのコンポーネントが
// 複数あるときは、name か、name に直接依存するもの（kube-apiserver は etcd のデータに書く。Cluster.recordDataWriter）と比べる。
func previewData(name domain.ComponentName, h domain.DataHistory, defs []domain.ComponentDefinition, planned map[domain.ComponentName]domain.PlannedReference) DataPreview {
	out := DataPreview{Component: name, Incomplete: h.Incomplete}
	seen := map[domain.SourceName]bool{}
	for _, w := range h.Writers {
		if seen[w.Source] {
			continue
		}
		seen[w.Source] = true
		i := slices.IndexFunc(defs, func(d domain.ComponentDefinition) bool {
			return d.Source == w.Source && (d.Name == name || slices.Contains(d.DependsOn, name))
		})
		if i < 0 {
			continue
		}
		reference := planned[defs[i].Name]
		newest, order := domain.CompareData(h.WritersOf(w.Source), reference)
		out.Sources = append(out.Sources, DataSourcePreview{Source: w.Source, Newest: newest, Planned: reference, Order: order})
	}
	return out
}
