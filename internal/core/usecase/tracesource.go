package usecase

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// SourceMatch は、トレースを読むときに開くソースと、コンポーネントの最後に成功したビルドのソースの比較。
type SourceMatch string

const (
	// SourceSame は、コミットも、書き換えも、作業ツリーのコミットしていない変更の有無も同じこと。
	SourceSame SourceMatch = "same"
	// SourceDifferent は、違うこと。最後のビルドがないときも含む。
	SourceDifferent SourceMatch = "different"
	// SourceUnknown は、トレースにこのコンポーネントのソースが残っていないので、最後のビルドのソースで開くこと。行がずれうる。
	SourceUnknown SourceMatch = "unknown"
)

// NavigationBlock は、トレースのソースで、CodeNavigator への問い合わせ（定義、実装、呼び出し元、語の種類）に答えられない理由。
// 答えられなくても、ファイルの中身は git の履歴から開ける。
type NavigationBlock string

const (
	// NavigationAvailable は、答えられること。
	NavigationAvailable NavigationBlock = ""
	// NavigationRemoved は、取り出したソースのディレクトリがないこと（使っていないバージョンを消したときなど）。
	NavigationRemoved NavigationBlock = "removed"
	// NavigationWorkTree は、作業ツリーで記録したトレースで、最後のビルドがそのときと違うこと。CodeNavigator は作業ツリーの
	// いまの中身を読むので、記録したコミットの中身と行が合わない。
	NavigationWorkTree NavigationBlock = "work-tree"
)

// TraceOrigin は、トレースのステップをどのソースで開くか。
type TraceOrigin struct {
	Match SourceMatch
	// Source は開くソース。
	Source domain.BuildSource
	// Current は、コンポーネントの最後に成功したビルドのソース。なければ nil。
	Current *domain.BuildSource
	// Navigation は、CodeNavigator への問い合わせに答えられない理由。
	Navigation NavigationBlock
}

// TraceReading は、トレースを記録したときのソースで答える SourceView と LineDetails。Close は呼ばない。
type TraceReading struct {
	Origin  TraceOrigin
	Sources *SourceView
	Lines   *LineDetails
}

// SourceLocator は、最後に成功したビルドのソースと、参照先ごとのソースの置き場を返す。*Cluster が満たす。
type SourceLocator interface {
	SourceLister
	PreparedAt(ctx context.Context, component domain.ComponentName, src domain.ResolvedSource) (domain.PreparedSource, error)
}

var _ SourceLocator = (*Cluster)(nil)

// TraceReadingsConfig は TraceReadings を組み立てる入力。
type TraceReadingsConfig struct {
	Traces  port.TraceStore
	Locator SourceLocator
	Sources *SourceView
	Lines   *LineDetails
	// DirExists は、ディレクトリがあるかを返す。nil なら os.Stat で調べる。
	DirExists func(dir string) bool
}

// TraceReadings は、トレースのステップを、記録したときに動いていたビルドのソース（TraceHeader.Sources と Edits）で開く。
// 別のバージョンを動かしているときに前のトレースを開いても、行が記録した処理と合う。
type TraceReadings struct {
	cfg TraceReadingsConfig

	mu sync.Mutex
	// headers は、読んだトレースの見出し。見出しは作ったときに決まって変わらない。トレースを読むとすべてのステップを読むので、
	// 問い合わせのたびには読まない。
	headers map[domain.TraceID]domain.TraceHeader
}

// NewTraceReadings は TraceReadings を返す。入力に欠けがあれば error を返す。
func NewTraceReadings(cfg TraceReadingsConfig) (*TraceReadings, error) {
	if cfg.Traces == nil || cfg.Locator == nil || cfg.Sources == nil || cfg.Lines == nil {
		return nil, errors.New("trace readings: traces, locator, sources and lines are required")
	}
	if cfg.DirExists == nil {
		cfg.DirExists = func(dir string) bool {
			info, err := os.Stat(dir)
			return err == nil && info.IsDir()
		}
	}
	return &TraceReadings{cfg: cfg, headers: map[domain.TraceID]domain.TraceHeader{}}, nil
}

// At は、トレース id のコンポーネント component のソースで答えるものを返す。トレースがなければ domain.ErrNotFound を返す。トレースに
// ソースが残っていなければ最後のビルドのソースで答え、それもなければ domain.ErrNotFound を返す。
func (r *TraceReadings) At(ctx context.Context, id domain.TraceID, component domain.ComponentName) (TraceReading, error) {
	h, err := r.header(ctx, id)
	if err != nil {
		return TraceReading{}, fmt.Errorf("trace readings: %w", err)
	}
	origin, err := r.origin(ctx, h, component)
	if err != nil {
		return TraceReading{}, fmt.Errorf("trace readings: trace %s: %w", id, err)
	}
	at := r.sources(ctx, h, component, origin.Source)
	return TraceReading{Origin: origin, Sources: r.cfg.Sources.At(at), Lines: r.cfg.Lines.At(at)}, nil
}

func (r *TraceReadings) header(ctx context.Context, id domain.TraceID) (domain.TraceHeader, error) {
	r.mu.Lock()
	h, ok := r.headers[id]
	r.mu.Unlock()
	if ok {
		return h, nil
	}
	t, err := r.cfg.Traces.Get(ctx, id)
	if err != nil {
		return domain.TraceHeader{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.headers[id] = t.Header
	return t.Header, nil
}

func (r *TraceReadings) origin(ctx context.Context, h domain.TraceHeader, component domain.ComponentName) (TraceOrigin, error) {
	var current *domain.BuildSource
	last, err := lastBuild(r.cfg.Locator, component)
	switch {
	case err == nil:
		current = &last
	case !errors.Is(err, domain.ErrNotFound):
		return TraceOrigin{}, err
	}
	src, ok := recordedSource(h, component, current)
	switch {
	case !ok && current == nil:
		return TraceOrigin{}, fmt.Errorf("the source of %s was not recorded: %w", component, err)
	case !ok:
		return r.withNavigation(TraceOrigin{Match: SourceUnknown, Source: last, Current: current}), nil
	case current != nil && sameBuild(last, src, h.Edits[component]):
		return r.withNavigation(TraceOrigin{Match: SourceSame, Source: last, Current: current}), nil
	}
	prepared, err := r.cfg.Locator.PreparedAt(ctx, component, src)
	if err != nil {
		return TraceOrigin{}, err
	}
	prepared.Build.Edit = h.Edits[component]
	return r.withNavigation(TraceOrigin{Match: SourceDifferent, Source: prepared.Build, Current: current}), nil
}

func (r *TraceReadings) withNavigation(o TraceOrigin) TraceOrigin {
	switch {
	case o.Match == SourceDifferent && o.Source.Resolved.WorkTree != "":
		o.Navigation = NavigationWorkTree
	case !r.cfg.DirExists(o.Source.Dir):
		o.Navigation = NavigationRemoved
	}
	return o
}

// recordedSource は、見出し h から、component を記録したときの参照先を返す。コンポーネントごとの参照先を残していない前の形式の
// トレース（Sources が空）では、どのコンポーネントも同じリポジトリの同じコミットだったので、代表の参照先が、最後のビルド current と
// 同じリポジトリのときだけ、それを返す。
func recordedSource(h domain.TraceHeader, component domain.ComponentName, current *domain.BuildSource) (domain.ResolvedSource, bool) {
	if len(h.Sources) > 0 {
		src, ok := h.Sources[component]
		return src, ok
	}
	ok := h.Source.Commit != "" && current != nil && current.Resolved.Spec.Location == h.Source.Spec.Location
	return h.Source, ok
}

// sameBuild は、build が、参照先 src に書き換え edit を重ねたビルドと同じソースかを返す。
func sameBuild(build domain.BuildSource, src domain.ResolvedSource, edit domain.EditVersionID) bool {
	return build.Resolved.Commit == src.Commit && build.Resolved.WorkTree == src.WorkTree &&
		build.Resolved.Dirty == src.Dirty && build.Resolved.Spec.Location == src.Spec.Location && build.Edit == edit
}

// traceSources は、トレースを記録したときの、コンポーネントごとのソース。
type traceSources []ComponentSource

func (s traceSources) Sources() []ComponentSource { return s }

// sources は、source で開く component と、見出し h に参照先が残っているほかのコンポーネントのソースを返す。ほかのコンポーネントを
// 入れるのは、コンポーネントをまたいでステップを行き来するあいだ、CodeNavigator を閉じずに使い続けるため
// （navigatorPool.acquire）。
func (r *TraceReadings) sources(ctx context.Context, h domain.TraceHeader, component domain.ComponentName, source domain.BuildSource) traceSources {
	out := traceSources{{Component: component, Source: domain.PreparedSource{Build: source}}}
	for name := range h.Sources {
		if name == component {
			continue
		}
		if o, err := r.origin(ctx, h, name); err == nil {
			out = append(out, ComponentSource{Component: name, Source: domain.PreparedSource{Build: o.Source}})
		}
	}
	return out
}
