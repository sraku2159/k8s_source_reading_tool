package usecase

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// ProbeOrigin は、一覧に出す観測する箇所の出どころ。
type ProbeOrigin string

const (
	// ProbeBuiltin は、ツールに組み込んだ定義（port.ProbeCatalog が返すもの）。
	ProbeBuiltin ProbeOrigin = "builtin"
	// ProbeAdded は、使う人が足した定義（ProbeOverrides.Set）。
	ProbeAdded ProbeOrigin = "added"
)

// ListedProbe は、ProbeOverrides.List が返す1つの観測する箇所。
type ListedProbe struct {
	Probe  domain.Probe
	Origin ProbeOrigin
	// Removed は、組み込みの定義を外したこと（ProbeOverrides.Remove）。記録には使わない。Restore で戻せる。
	Removed bool
	// Replaces は、足した定義が、同じ ID の組み込みの定義の代わりになっていること（組み込みのほうは一覧に出さない）。
	Replaces bool
	// Inactive は、行を観測する足した定義で、書いたときのソースの版（コミット）が今の参照先と違うこと。行は版で
	// 変わるので、違う版では使わない（port.ProbeCatalog の決まりと同じ）。
	Inactive bool
	// NotInEdit は、行を観測する定義で、ビルドに重ねた書き換えの版がその行を書き換えたか消したこと。版の中身に
	// 対応する行がないので、Probe.Line は 0 にする（ProbeEditor.List だけが付ける）。その版の記録には使わない。
	NotInEdit bool
	// Missing は、外した組み込みの定義の ID が、今の組み込みの定義にないこと（ツールを新しくしてなくなった ID。ゴールに残した
	// 外した ID で起きる。docs/decisions/0031-goal-store.md の案2）。記録には効かない。Probe は ID と Component だけを持ち、
	// Removed も付ける。Restore で外したマークを消せる。
	Missing bool
	// Unplaced は、定義を、今の参照先のソースに置けなかった理由（関数がない、行が見つからないなど。#786）。空なら置けたか、
	// ソースからは分からない。組み込みの定義は記録に使わず、行の定義は Probe.Line が 0。足した定義は ProbeEditor.List だけが
	// 付け、記録にはそのまま使う（ソースでは分からないことがあるので、追跡の方式がバイナリでもう一度確かめ、観測できなければ
	// 外す）。UnplacedLines と UnplacedVariables は、domain.UnplacedProbe の Lines と Variables。
	Unplaced          domain.UnplacedReason
	UnplacedLines     []int
	UnplacedVariables []string
}

// ProbeOverrides は、組み込みの観測する箇所の定義（port.ProbeCatalog）に、使う人が足した定義と、外した組み込みの
// 定義の ID を重ねる（#399、要件の「データの追跡とソースコードリーディング」の受入条件）。それ自身が
// port.ProbeCatalog を満たすので、Recorder の Probes に渡せば、次に記録を始めるときから効く。記録の途中に効かせる
// には、変えたあとに Tracing.ReloadProbes を呼ぶ（ProbeEditor がまとめて行う）。
//
// 足す定義は probes.yaml と同じ力を持つ（入口、行、戻り、条件、取り出す式、ステップの種類）。同じコンポーネントで
// 組み込みと同じ ID の定義を足すと、組み込みの代わりになる。重ねた内容はメモリにだけ持ち、ツールを終えると消える。
// 複数の goroutine から呼んでよい。
type ProbeOverrides struct {
	base port.ProbeCatalog

	mu sync.Mutex
	ov overlay
}

var _ port.ProbeCatalog = (*ProbeOverrides)(nil)

// NewProbeOverrides は、base に何も重ねていない ProbeOverrides を返す。
func NewProbeOverrides(base port.ProbeCatalog) *ProbeOverrides {
	return &ProbeOverrides{base: base, ov: overlay{removed: map[probeRef]bool{}}}
}

// ProbesFor は、base の定義から外したものと足した定義で置き換えたものを除き、足した定義をその後ろに足して返す
// （port.ProbeCatalog）。行を観測する足した定義は、書いたときの版と src の版が同じときだけ返す。
func (o *ProbeOverrides) ProbesFor(ctx context.Context, component domain.ComponentName, src domain.ResolvedSource) ([]domain.Probe, error) {
	base, err := o.base.ProbesFor(ctx, component, src)
	if err != nil {
		return nil, err
	}
	return o.snapshot().apply(component, src, base), nil
}

// UnplacedFor は、base が src に置けなかった定義のうち、外したものと、src で使う足した定義で置き換えたものを除いて返す
// （port.ProbeCatalog）。どちらも記録には使わないので、置けなかったことを知らせなくてよい。
func (o *ProbeOverrides) UnplacedFor(ctx context.Context, component domain.ComponentName, src domain.ResolvedSource) ([]domain.UnplacedProbe, error) {
	base, err := o.base.UnplacedFor(ctx, component, src)
	if err != nil {
		return nil, err
	}
	return o.snapshot().unplaced(component, src, base), nil
}

// IDs は、base の ID に、足した定義の ID を加えて返す（port.ProbeCatalog）。外した ID も含む。
func (o *ProbeOverrides) IDs(ctx context.Context, component domain.ComponentName) ([]domain.ProbeID, error) {
	base, err := o.base.IDs(ctx, component)
	if err != nil {
		return nil, err
	}
	out := slices.Clone(base)
	for _, a := range o.snapshot().addedFor(component) {
		if !slices.Contains(out, a.probe.ID) {
			out = append(out, a.probe.ID)
		}
	}
	return out, nil
}

// Check は base に確かめてもらう（port.ProbeCatalog）。
func (o *ProbeOverrides) Check(ctx context.Context, p domain.Probe, src domain.ResolvedSource) (domain.UnplacedProbe, bool, error) {
	return o.base.Check(ctx, p, src)
}

// List は、src でのコンポーネントの観測する箇所を、組み込み（base の順。外したものも Removed で出す）、src に置けなかった
// 組み込み（base の UnplacedFor の順。Unplaced で出す）、足した定義（ID の順。今の版で使わない行の定義も Inactive で
// 出す）、組み込みにない外した ID（ID の順。Missing で出す）の順に返す。同じ ID の足した定義で置き換えた組み込みは、
// 置けなかったものも出さない。
func (o *ProbeOverrides) List(ctx context.Context, component domain.ComponentName, src domain.ResolvedSource) ([]ListedProbe, error) {
	base, err := o.base.ProbesFor(ctx, component, src)
	if err != nil {
		return nil, err
	}
	unplaced, err := o.base.UnplacedFor(ctx, component, src)
	if err != nil {
		return nil, err
	}
	return o.snapshot().list(component, src, base, unplaced), nil
}

// Set は、定義を足す。同じコンポーネントで同じ ID の足した定義があれば置き換える。p が domain.Probe.Validate を
// 満たさなければ domain.ErrInvalidArgument を包んで返す。行を観測する定義は src の版（コミット）で書いたものとして
// 持ち、その版のときだけ使う。src.Commit が空なら domain.ErrInvalidArgument を返す。
func (o *ProbeOverrides) Set(_ context.Context, p domain.Probe, src domain.ResolvedSource) error {
	if err := p.Validate(); err != nil {
		return err
	}
	a := addedProbe{probe: p}
	if p.Point() == domain.ProbeLine {
		if src.Commit == "" {
			return fmt.Errorf("probe %q observes a line, but the source has no commit to pin it to: %w", p.ID, domain.ErrInvalidArgument)
		}
		a.commit = src.Commit
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.ov = o.ov.withAdded(a)
	return nil
}

// Remove は、コンポーネントの ID の観測する箇所を外す（どちらも次に定義を引くときから効く）。足した定義なら消す。足した定義が
// 組み込みの同じ ID の代わりだったときと、組み込みの定義を外すときは、外したマークを付ける（足した定義を消したあとに組み込みの
// 同じ ID が出てこないように）。src は、コンポーネントを最後にビルドした参照先で、足した定義が組み込みの代わりかを src の
// 組み込みの定義で見分ける。src.Commit が空（まだビルドしていない）なら、どの定義を置けるか分からないので、組み込みにある ID
// （port.ProbeCatalog.IDs）はどれも組み込みの定義とみなす。組み込みにも（src に置けなかったものを含む）、足した定義にも、外した
// マークにもない ID なら、何も変えずに domain.ErrNotFound を包んで返す。コンポーネントか ID が空なら domain.ErrInvalidArgument
// を包んで返す。
func (o *ProbeOverrides) Remove(ctx context.Context, component domain.ComponentName, id domain.ProbeID, src domain.ResolvedSource) error {
	ref, err := newProbeRef(component, id)
	if err != nil {
		return err
	}
	builtin, unplaced, err := o.isBuiltin(ctx, ref, src)
	if err != nil {
		return err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if !builtin && !unplaced && !o.ov.has(ref) {
		return fmt.Errorf("remove probe %s %s: no such probe: %w", component, id, domain.ErrNotFound)
	}
	o.ov = o.ov.withRemoved(ref, builtin)
	return nil
}

// isBuiltin は、ref が src の組み込みの定義か（placed）と、src に置けなかった組み込みの定義か（unplaced）を返す。まだビルドして
// いない src では、組み込みにある ID をどれも placed にする。
func (o *ProbeOverrides) isBuiltin(ctx context.Context, ref probeRef, src domain.ResolvedSource) (placed, unplaced bool, err error) {
	if src.Commit == "" {
		ids, err := o.base.IDs(ctx, ref.component)
		return slices.Contains(ids, ref.probe), false, err
	}
	base, err := o.base.ProbesFor(ctx, ref.component, src)
	if err != nil {
		return false, false, err
	}
	if slices.ContainsFunc(base, func(p domain.Probe) bool { return p.ID == ref.probe }) {
		return true, false, nil
	}
	us, err := o.base.UnplacedFor(ctx, ref.component, src)
	if err != nil {
		return false, false, err
	}
	return false, slices.ContainsFunc(us, func(u domain.UnplacedProbe) bool { return u.Probe.ID == ref.probe }), nil
}

// Restore は、Remove で外した組み込みの定義を戻す。外していなければ domain.ErrNotFound を、コンポーネントか ID が
// 空なら domain.ErrInvalidArgument を包んで返す。足した定義は戻さない（消した定義はもう一度 Set する）。
func (o *ProbeOverrides) Restore(_ context.Context, component domain.ComponentName, id domain.ProbeID) error {
	ref, err := newProbeRef(component, id)
	if err != nil {
		return err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	next, ok := o.ov.withoutRemoved(ref)
	if !ok {
		return fmt.Errorf("probe %s %s is not removed: %w", component, id, domain.ErrNotFound)
	}
	o.ov = next
	return nil
}

// Overlay は、今重ねている内容を、ゴールに残す形（domain.GoalProbes）で返す。足した定義はコンポーネント、ID の順、外した
// 組み込みの ID もコンポーネント、ID の順に並べる。返した値は ProbeOverrides と中身を共有しない。
func (o *ProbeOverrides) Overlay() domain.GoalProbes {
	return o.snapshot().toGoal()
}

// Replace は、重ねている内容を p に置き換える（ゴールを開いたときに、そのゴールのものにする。
// docs/decisions/0031-goal-store.md の「観測する箇所をゴールごとに持つ形」）。p が domain.GoalProbes.Validate を満たさなければ、
// 置き換えずに domain.ErrInvalidArgument を包んで返す。
func (o *ProbeOverrides) Replace(p domain.GoalProbes) error {
	if err := p.Validate(); err != nil {
		return err
	}
	ov := overlayFromGoal(p)
	o.mu.Lock()
	defer o.mu.Unlock()
	o.ov = ov
	return nil
}

func (o *ProbeOverrides) snapshot() overlay {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.ov
}

func newProbeRef(component domain.ComponentName, id domain.ProbeID) (probeRef, error) {
	if component == "" || id == "" {
		return probeRef{}, fmt.Errorf("probe %q %q needs both a component and an ID: %w", component, id, domain.ErrInvalidArgument)
	}
	return probeRef{component, id}, nil
}

// addedProbe は、使う人が足した定義。commit は、行を観測する定義のときだけ、書いたときのソースの版。
type addedProbe struct {
	probe  domain.Probe
	commit string
}

func (a addedProbe) ref() probeRef { return probeRef{a.probe.Component, a.probe.ID} }

// activeFor は、src の版でこの定義を使うか。
func (a addedProbe) activeFor(src domain.ResolvedSource) bool {
	return a.commit == "" || a.commit == src.Commit
}

// overlay は、重ねる内容。値として扱い、変えるときは with... で新しい値を作る（もとの値は変えない）ので、
// 取り出した値はロックなしで読める。
type overlay struct {
	// added は、足した定義をコンポーネント、ID の順に並べたもの。
	added []addedProbe
	// removed は、外したマーク。
	removed map[probeRef]bool
}

// has は、ref を足したか、外したマークを付けたか。
func (ov overlay) has(ref probeRef) bool {
	return ov.removed[ref] || slices.ContainsFunc(ov.added, func(a addedProbe) bool { return a.ref() == ref })
}

func (ov overlay) withAdded(a addedProbe) overlay {
	added := slices.DeleteFunc(slices.Clone(ov.added), func(x addedProbe) bool { return x.ref() == a.ref() })
	added = append(added, a)
	slices.SortFunc(added, func(x, y addedProbe) int { return compareProbeRef(x.ref(), y.ref()) })
	return overlay{added: added, removed: ov.removed}
}

// withRemoved は、ref の足した定義を消し、外したマークを付ける。ref が足した定義で、組み込みに同じ ID がない（builtin が
// false）ときは、マークを付けない（隠す組み込みがなく、付けると一覧に組み込みにない外した ID として残るため）。
func (ov overlay) withRemoved(ref probeRef, builtin bool) overlay {
	wasAdded := slices.ContainsFunc(ov.added, func(x addedProbe) bool { return x.ref() == ref })
	added := slices.DeleteFunc(slices.Clone(ov.added), func(x addedProbe) bool { return x.ref() == ref })
	if wasAdded && !builtin {
		return overlay{added: added, removed: ov.removed}
	}
	removed := maps.Clone(ov.removed)
	removed[ref] = true
	return overlay{added: added, removed: removed}
}

func (ov overlay) withoutRemoved(ref probeRef) (overlay, bool) {
	if !ov.removed[ref] {
		return ov, false
	}
	removed := maps.Clone(ov.removed)
	delete(removed, ref)
	return overlay{added: ov.added, removed: removed}, true
}

// toGoal は、重ねる内容をゴールに残す形にする。ov は変えない。
func (ov overlay) toGoal() domain.GoalProbes {
	var p domain.GoalProbes
	for _, a := range ov.added {
		probe := a.probe
		probe.Extract = slices.Clone(probe.Extract)
		p.Added = append(p.Added, domain.AddedProbe{Probe: probe, Commit: a.commit})
	}
	for _, r := range slices.SortedFunc(maps.Keys(ov.removed), compareProbeRef) {
		p.Removed = append(p.Removed, domain.ProbeRef{Component: r.component, ID: r.probe})
	}
	return p
}

// overlayFromGoal は、ゴールに残した内容から重ねる内容を作る。p は変えない。
func overlayFromGoal(p domain.GoalProbes) overlay {
	ov := overlay{removed: map[probeRef]bool{}}
	for _, r := range p.Removed {
		ov.removed[probeRef{r.Component, r.ID}] = true
	}
	for _, a := range p.Added {
		probe := a.Probe
		probe.Extract = slices.Clone(probe.Extract)
		ov.added = append(ov.added, addedProbe{probe: probe, commit: a.Commit})
	}
	slices.SortFunc(ov.added, func(x, y addedProbe) int { return compareProbeRef(x.ref(), y.ref()) })
	return ov
}

func compareProbeRef(x, y probeRef) int {
	return cmp.Or(cmp.Compare(x.component, y.component), cmp.Compare(x.probe, y.probe))
}

// unplaced は、base（置けなかった組み込みの定義）から、外したものと、src で使う足した定義で置き換えたものを除く。
// base は変えない。
func (ov overlay) unplaced(component domain.ComponentName, src domain.ResolvedSource, base []domain.UnplacedProbe) []domain.UnplacedProbe {
	replaced := map[domain.ProbeID]bool{}
	for _, a := range ov.addedFor(component) {
		if a.activeFor(src) {
			replaced[a.probe.ID] = true
		}
	}
	var out []domain.UnplacedProbe
	for _, u := range base {
		if !ov.removed[probeRef{component, u.Probe.ID}] && !replaced[u.Probe.ID] {
			out = append(out, u)
		}
	}
	return out
}

// addedFor は、コンポーネントの足した定義を ID の順に返す。
func (ov overlay) addedFor(component domain.ComponentName) []addedProbe {
	var out []addedProbe
	for _, a := range ov.added {
		if a.probe.Component == component {
			out = append(out, a)
		}
	}
	return out
}

// apply は、base に重ねた結果を返す。組み込みの定義を置き換えた足した定義は、組み込みの CarryTo（画面では変えられない）を
// 引き継ぐ。base は変えない。
func (ov overlay) apply(component domain.ComponentName, src domain.ResolvedSource, base []domain.Probe) []domain.Probe {
	var active []domain.Probe
	replaced := map[domain.ProbeID]bool{}
	carryTo := map[domain.ProbeID]domain.ProbeID{}
	for _, p := range base {
		carryTo[p.ID] = p.CarryTo
	}
	for _, a := range ov.addedFor(component) {
		if a.activeFor(src) {
			p := a.probe
			p.CarryTo = carryTo[p.ID]
			active = append(active, p)
			replaced[a.probe.ID] = true
		}
	}
	out := slices.DeleteFunc(slices.Clone(base), func(p domain.Probe) bool {
		return replaced[p.ID] || ov.removed[probeRef{component, p.ID}]
	})
	return append(out, active...)
}

// list は、List の結果を作る。base は変えない。
func (ov overlay) list(component domain.ComponentName, src domain.ResolvedSource, base []domain.Probe, unplaced []domain.UnplacedProbe) []ListedProbe {
	added := ov.addedFor(component)
	replaces := map[domain.ProbeID]bool{}
	for _, a := range added {
		if a.activeFor(src) {
			replaces[a.probe.ID] = true
		}
	}
	builtinIDs := map[domain.ProbeID]bool{}
	var out []ListedProbe
	for _, p := range base {
		builtinIDs[p.ID] = true
		if replaces[p.ID] {
			continue
		}
		out = append(out, ListedProbe{Probe: p, Origin: ProbeBuiltin, Removed: ov.removed[probeRef{component, p.ID}]})
	}
	for _, u := range unplaced {
		builtinIDs[u.Probe.ID] = true
		if replaces[u.Probe.ID] {
			continue
		}
		out = append(out, ListedProbe{
			Probe: u.Probe, Origin: ProbeBuiltin, Removed: ov.removed[probeRef{component, u.Probe.ID}],
			Unplaced: u.Reason, UnplacedLines: slices.Clone(u.Lines), UnplacedVariables: slices.Clone(u.Variables),
		})
	}
	addedIDs := map[domain.ProbeID]bool{}
	for _, a := range added {
		addedIDs[a.probe.ID] = true
		out = append(out, ListedProbe{
			Probe: a.probe, Origin: ProbeAdded,
			Replaces: builtinIDs[a.probe.ID] && a.activeFor(src), Inactive: !a.activeFor(src),
		})
	}
	return append(out, ov.missing(component, builtinIDs, addedIDs)...)
}

// missing は、コンポーネントの外したマークのうち、組み込みにも足した定義にもない ID を、ID の順に一覧の形で返す。
func (ov overlay) missing(component domain.ComponentName, builtin, added map[domain.ProbeID]bool) []ListedProbe {
	var out []ListedProbe
	for _, r := range slices.SortedFunc(maps.Keys(ov.removed), compareProbeRef) {
		if r.component != component || builtin[r.probe] || added[r.probe] {
			continue
		}
		out = append(out, ListedProbe{
			Probe: domain.Probe{ID: r.probe, Component: component}, Origin: ProbeBuiltin, Removed: true, Missing: true,
		})
	}
	return out
}
