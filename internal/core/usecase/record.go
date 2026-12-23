package usecase

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// RecorderConfig は Recorder を組み立てる入力。
type RecorderConfig struct {
	Tracer port.Tracer
	Probes port.ProbeCatalog
	// Facts は、定義の式が読む runtime.curg の項目が、ビルドしたバイナリにあるかを調べる（domain.GoroutineFacts）。
	// ビルドに使った Go が古くて項目がなければ、その値だけを取り出さず、トレースの見出しに理由を残す
	// （domain.TraceHeader.MissingValues）。nil なら調べず、項目のない定義は Tracer が断る。
	Facts *FactCollector
	// EditedLines は、書き換えた版を重ねてビルドしたプロセス（Target.Edit）で、行の観測を版の中身の行に移す。
	// 版で書き換えた行と消した行の観測は付けない。nil なら移さない（版で行がずれたファイルでは違う行に付く）。
	EditedLines *EditedProbeLines
	// Rules は関連付けのルール。順に試し、Link の順もこの順にする。
	Rules []port.CorrelationRule
	Store port.TraceStore
	// Objects は、イベントが指すオブジェクトを返す。あれば、完了するときにトレースを送信したデータに関係する処理に
	// 絞る（docs/decisions/0016-trace-filtering.md）。nil なら絞らない。
	Objects port.ObjectIdentifier
	// Events は、保存したステップを UI に配信する先（PublishStep）。nil なら配信しない。配信に失敗しても記録は
	// 続ける（UI は TraceService で読み直せる）。
	Events port.EventPublisher
	// Captures は、詳しく記録する関数の入口でプロセスのスナップショットを取る実装（docs/decisions/0019-detailed-functions.md の案G）。
	// Captures か DetailedFunctions が nil ならスナップショットを取らない。スナップショットの取り付けや計画に失敗しても記録は止めない
	// （TraceResult.CaptureSkips にスナップショットを取らなかったマークを残す）。
	Captures port.Captures
	// Net は、Service へのアクセスなど宛先が書き換わった接続を観測する実装（docs/decisions/0030-service-access-events.md）。
	// nil なら観測しない。Start のときに、記録の対象（Start の targets）のコンポーネントすべてに取り付ける。関数の観測する
	// 箇所の定義があるかとは関係なく取り付ける（#668）。取り付ける先のないコンポーネント（domain.ErrNotFound）は飛ばす。
	// どのコンポーネントにも付かなかったら OnError で知らせる。観測したアクセスは TraceStore.AppendAccess で足し、
	// ステップと同じ ID の並びで関連付けのルールに渡す。
	Net port.NetObserver
	// OnError は、記録は続けるが知らせたい誤りを受け取る。いまは、Net があるのにどのコンポーネントにも接続の観測が
	// 付かなかったとき（domain.ErrNotFound を包んだ誤り）に呼ぶ。nil なら捨てる。
	OnError func(error)
	// DetailedFunctions は、スナップショットを取る関数の一覧。Start のときに読む。
	DetailedFunctions DetailedFunctionLister
	// CaptureBudget は、コンポーネントのコンテナごとに残すスナップショットの DiskUsage の合計の上限（バイト）。
	// 0 なら DefaultCaptureBudget。負なら error。
	CaptureBudget int64
	// Now はトレースを完了する時刻を返す。nil なら time.Now。
	Now func() time.Time
}

// Recorder は、追跡の方式から届いたイベントを、観測する箇所の定義と関連付けのルールでトレースのステップに
// まとめ、トレースの保存先に書くユースケース（要件の「データの追跡とソースコードリーディング」）。
// 1回の記録は Start で始めて Recording.Stop で終える。記録どうしは独立している。
type Recorder struct {
	tracer  port.Tracer
	probes  port.ProbeCatalog
	facts   *FactCollector
	lines   *EditedProbeLines
	rules   []port.CorrelationRule
	store   port.TraceStore
	objects port.ObjectIdentifier
	events  port.EventPublisher
	now     func() time.Time

	net     port.NetObserver
	onError func(error)

	captures      port.Captures
	detailed      DetailedFunctionLister
	captureBudget int64
}

// NewRecorder は Recorder を返す。入力に欠けがあれば error を返す。
func NewRecorder(cfg RecorderConfig) (*Recorder, error) {
	var missing []string
	for _, p := range []struct {
		name string
		set  bool
	}{
		{"Tracer", cfg.Tracer != nil},
		{"Probes", cfg.Probes != nil},
		{"Store", cfg.Store != nil},
	} {
		if !p.set {
			missing = append(missing, p.name)
		}
	}
	if slices.Contains(cfg.Rules, nil) {
		missing = append(missing, "Rules (nil rule)")
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("recorder: missing %s", strings.Join(missing, ", "))
	}
	if cfg.CaptureBudget < 0 {
		return nil, fmt.Errorf("recorder: capture budget %d is negative: %w", cfg.CaptureBudget, domain.ErrInvalidArgument)
	}
	budget := cfg.CaptureBudget
	if budget == 0 {
		budget = DefaultCaptureBudget
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	onError := cfg.OnError
	if onError == nil {
		onError = func(error) {}
	}
	return &Recorder{
		tracer:  cfg.Tracer,
		probes:  cfg.Probes,
		facts:   cfg.Facts,
		lines:   cfg.EditedLines,
		rules:   slices.Clone(cfg.Rules),
		store:   cfg.Store,
		objects: cfg.Objects,
		events:  cfg.Events,
		now:     now,
		net:     cfg.Net,
		onError: onError,

		captures:      cfg.Captures,
		detailed:      cfg.DetailedFunctions,
		captureBudget: budget,
	}, nil
}

// probesFor は、t のプロセスに付ける観測する箇所の定義を Probes に入れて返す。ビルドしたバイナリにない項目を読む値は
// 除く（fit）。ビルドに書き換えた版を重ねていれば、行の観測を版の中身の行に移し、版で書き換えた行と消した行の観測は除く
// （EditedProbeLines）。
func (r *Recorder) probesFor(ctx context.Context, t Target) (domain.FittedProbes, error) {
	fitted, err := r.fit(ctx, t)
	if err != nil {
		return domain.FittedProbes{}, err
	}
	moved, _, err := r.lines.Move(ctx, t.Source, t.Edit, fitted.Probes)
	if err != nil {
		return domain.FittedProbes{}, fmt.Errorf("probes for %s: %w", t.Process.Component, err)
	}
	var detailed []domain.DetailedFunction
	if r.detailed != nil {
		detailed = r.detailed.List()
	}
	fitted.Probes = withDetailedFunctions(moved, t.Process.Component, detailed)
	return fitted, nil
}

// fit は、t の観測する箇所の定義を引き、ビルドしたバイナリにない runtime.curg の項目を読む値を除く
// （domain.FitProbes）。そのような項目を読む定義がなければ、バイナリは読まない。
func (r *Recorder) fit(ctx context.Context, t Target) (domain.FittedProbes, error) {
	probes, err := r.probes.ProbesFor(ctx, t.Process.Component, t.Source)
	if err != nil {
		return domain.FittedProbes{}, fmt.Errorf("probes for %s: %w", t.Process.Component, err)
	}
	var facts domain.Facts
	if keys := domain.GoroutineFacts(probes); r.facts != nil && len(keys) > 0 {
		target := domain.FactTarget{Component: t.Process.Component, Source: t.Source}
		if facts, err = r.facts.Collect(ctx, target, keys); err != nil {
			return domain.FittedProbes{}, fmt.Errorf("probes for %s: %w", t.Process.Component, err)
		}
	}
	return domain.FitProbes(probes, facts), nil
}

// withUnobserved は、header に、targets のコンポーネントごとの、観測しない定義（参照先のソースに置けなかったものと、条件が
// 読む項目がバイナリにないもの、#786）と、取り出さない値を足して返す。fitted は、もう引いたコンポーネントの定義。引けなかった
// コンポーネントは onError に知らせて除く（記録は止めない）。同じコンポーネントの2つめ以降の target は見ない（参照先は同じ）。
func (r *Recorder) withUnobserved(ctx context.Context, header domain.TraceHeader, targets []Target, fitted map[domain.ComponentName]domain.FittedProbes) domain.TraceHeader {
	unplaced := map[domain.ComponentName][]domain.UnplacedProbe{}
	missing := map[domain.ComponentName][]domain.MissingValue{}
	seen := map[domain.ComponentName]bool{}
	for _, t := range targets {
		c := t.Process.Component
		if seen[c] {
			continue
		}
		seen[c] = true
		f, ok := fitted[c]
		if !ok {
			var err error
			if f, err = r.fit(ctx, t); err != nil {
				r.onError(err)
			}
		}
		us, err := r.unobserved(ctx, t, f)
		if err != nil {
			r.onError(err)
		}
		if len(us) > 0 {
			unplaced[c] = us
		}
		if len(f.Missing) > 0 {
			missing[c] = f.Missing
		}
	}
	header.Unplaced, header.MissingValues = nil, nil
	if len(unplaced) > 0 {
		header.Unplaced = unplaced
	}
	if len(missing) > 0 {
		header.MissingValues = missing
	}
	return header
}

// unobserved は、t のコンポーネントの観測しない定義を、参照先のソースに置けなかったもの、f で外したものの順に返す。前のものを
// 引けなくても、後のものは誤りと一緒に返す。
func (r *Recorder) unobserved(ctx context.Context, t Target, f domain.FittedProbes) ([]domain.UnplacedProbe, error) {
	us, err := r.probes.UnplacedFor(ctx, t.Process.Component, t.Source)
	if err != nil {
		return f.Unplaced, fmt.Errorf("unplaced probes for %s: %w", t.Process.Component, err)
	}
	return slices.Concat(us, f.Unplaced), nil
}

// withDetailedFunctions は、probes のうち、component の詳しく記録する関数の中を観測する定義の Detail を
// domain.DetailFull にした新しいスライスを返す。Tracer はその観測で値を深く写す（#598）。probes は書き換えない。
// 純粋な関数。
func withDetailedFunctions(probes []domain.Probe, component domain.ComponentName, detailed []domain.DetailedFunction) []domain.Probe {
	keys := map[domain.DetailedFunctionKey]bool{}
	for _, f := range detailed {
		keys[f.Key()] = true
	}
	out := make([]domain.Probe, len(probes))
	for i, p := range probes {
		if keys[domain.DetailedFunctionKey{Component: component, Function: p.Function}] {
			p.Detail = domain.DetailFull
		}
		out[i] = p
	}
	return out
}

// Target は、追跡するプロセスと、その観測する箇所を引くソースの参照先。
type Target struct {
	Process domain.Process
	Source  domain.ResolvedSource
	// Edit は、プロセスのビルドに重ねた書き換えの版（BuildSource.Edit）。重ねていなければ空。
	Edit domain.EditVersionID
}

// Recording は記録の途中のトレース。Recorder.Start が返す。
type Recording struct {
	r      *Recorder
	id     domain.TraceID
	object domain.SubmittedObject
	// startup は、起動の記録（domain.TraceHeader.Startup）か。送信したデータに関係する処理に絞らない。
	startup bool
	// in は、すべてのセッションが流したもの（追跡のイベント、接続の観測のアクセス、捨てた数の知らせ）を書き手に
	// 渡す。Stop を始め、読み手がいなくなったら閉じる。
	in chan recorded

	// reloadMu は、Reload を1つずつにする（定義を引いてから SetProbes するまでに、別の Reload が古い定義で
	// 上書きしないため）。mu より先に取る。
	reloadMu sync.Mutex

	// mu は、下のフィールドを守る。記録の途中に Attach でセッションが増える。
	mu       sync.Mutex
	sessions []*boundSession
	// kinds は、観測する箇所ごとのステップの種類（domain.Probe.StepKind）。
	kinds map[probeRef]string
	// unread は、コンポーネントごとの、最後に観測する箇所を置いたときに外した値と定義。Reload は、これにないものだけを誤りで
	// 知らせる。
	unread map[domain.ComponentName][]unreadPart
	// declared は、トレースの見出しに書いた、観測しない定義。unplaced は、記録を始めたあとの Attach か Reload で置き直した
	// コンポーネントの、観測しない定義の移り変わり（domain.FollowUnplaced）で、declared から変わったコンポーネントの分を、完了
	// するときにトレースに入れる（TraceResult.Unplaced）。
	declared, unplaced map[domain.ComponentName][]domain.UnplacedProbe
	// readers は、イベントを読み終えていない追跡のセッションの数。
	readers int
	// nets は、Start で取り付けた接続の観測。netReaders は、そのうち読み終えていないものの数。接続の観測は記録を
	// 続ける理由にしない（idle は readers だけで決める）が、in を閉じるのは両方を読み終えてから。
	nets       []port.NetSession
	netReaders int
	// idle は、readers が 0 のあいだ閉じている（どのセッションのイベントも終わった）。Attach で読み手が増えたら
	// 新しいチャネルに替える。
	idle chan struct{}
	// attached は、記録の途中の Attach で読み手が増えるたびに、空いていれば1つ送る。
	attached chan struct{}
	// closed は、Stop を始めたこと。以降は Attach で取り付けない。inClosed は、in を閉じたこと。
	closed, inClosed bool
	// overhead は、完了するときにトレースに入れる追跡の負荷の計測値（SetOverhead）。
	overhead *domain.Overhead
	// startError は、完了するときにトレースに入れる、起動の操作の失敗（setStartError）。
	startError string
	// captures は、Start で取り付けたスナップショットの取り付けと、届いたマーク。
	captures *captureRun

	// done は、すべてのセッションのイベントを読み終えて、書き手が終わったら閉じる。
	done chan struct{}
	// stepped は、書き手がステップを1つ保存するたびに、空いていれば1つ送る（Tracing が静かな時間を測るのに使う）。
	stepped chan struct{}
	// 下のフィールドは書き手だけが書く。done が閉じたあとは誰でも読める。observed と ids は同じ並び（ステップと
	// アクセスを届いた順に並べる）。捨てた数の知らせも含め、どれも written で数える1つの ID の空間を共有する。
	observed []domain.Observation
	ids      []domain.StepID
	written  int
	writeErr error

	stopOnce sync.Once
	trace    domain.Trace
	stopErr  error
}

// ID は記録しているトレースの ID。
func (rec *Recording) ID() domain.TraceID { return rec.id }

// Start は、targets のプロセスごとに観測する箇所を引いて追跡を取り付け、header でトレースを作って記録を始める。
// 届いたイベントは、届いた順にステップとしてすぐにトレースの保存先に足す（記録の途中でも TraceStore.Get で読める）。
// 捨てた数の知らせ（domain.TracerEvent.Lost、domain.NetEvent.Lost）も、その位置にトレースの捨てた数の知らせとして足す。
//
// 観測する箇所の定義がないプロセスには追跡を取り付けない。どのプロセスにも定義がなければ domain.ErrInvalidArgument を返す。
// 追跡の方式が断った定義（式の誤りなど）は、それだけを外して記録を始め、理由と一緒に見出しに残す（TraceHeader.Unplaced）。
// どの定義も断られたら、起動の記録（TraceHeader.Startup）を除いて、理由を並べた domain.ErrInvalidArgument を返す。
// 接続の観測（RecorderConfig.Net）は、定義があるかと関係なく targets のコンポーネントすべてに取り付ける。
// 定義の取得、取り付け、観測する箇所の設定、トレースの作成のどれかに失敗したら、取り付けたものを外し、
// トレースを作らずにエラーを返す（トレースの作成が最後なので、作りかけのトレースは残らない）。
// トレースを作ったあと、詳しく記録する関数があるプロセスにスナップショットの取り付けをする（RecorderConfig.Captures）。
// スナップショットは Start のときのプロセスにだけ取り付ける（記録の途中の Attach では取り付けない）。
// ctx は準備のあいだだけ使う。記録は Stop を呼ぶまで続ける（ステップの保存には ctx の値だけを引き継ぐ）。
func (r *Recorder) Start(ctx context.Context, header domain.TraceHeader, targets []Target) (*Recording, error) {
	return r.start(ctx, header, targets, targets)
}

// start は Start の中身。all は、記録のあいだに取り付けるすべてのコンポーネント（targets を含む。Tracing.RecordStart）。
// 接続の観測をすべてに取り付け、置けなかった定義をすべての分だけ見出しに書く。接続の観測はプロセスではなくコンテナの
// ネットワークを見るので、まだ起動していないコンポーネントを含めてよい。
func (r *Recorder) start(ctx context.Context, header domain.TraceHeader, targets, all []Target) (*Recording, error) {
	kinds := map[probeRef]string{}
	type plan struct {
		target Target
		probes []domain.Probe
	}
	var plans []plan
	fitted := map[domain.ComponentName]domain.FittedProbes{}
	observed := 0
	for _, t := range targets {
		f, err := r.probesFor(ctx, t)
		if err != nil {
			return nil, err
		}
		fitted[t.Process.Component] = f
		probes := f.Probes
		if len(probes) == 0 {
			continue
		}
		for _, p := range probes {
			kinds[probeRef{t.Process.Component, p.ID}] = p.StepKind
		}
		plans = append(plans, plan{t, probes})
	}
	if len(plans) == 0 {
		return nil, fmt.Errorf("record trace: no probes for any target: %w", domain.ErrInvalidArgument)
	}

	var sessions []port.TraceSession
	var nets []port.NetSession
	fail := func(err error) (*Recording, error) {
		for _, s := range sessions {
			if derr := s.Detach(context.WithoutCancel(ctx)); derr != nil {
				err = fmt.Errorf("%w (and detach: %w)", err, derr)
			}
		}
		for _, s := range nets {
			if derr := s.Detach(context.WithoutCancel(ctx)); derr != nil {
				err = fmt.Errorf("%w (and detach: %w)", err, derr)
			}
		}
		return nil, err
	}
	for _, p := range plans {
		s, err := r.tracer.Attach(ctx, p.target.Process)
		if err != nil {
			return fail(fmt.Errorf("attach to %s (pid %d): %w", p.target.Process.Component, p.target.Process.PID, err))
		}
		sessions = append(sessions, s)
		c := p.target.Process.Component
		placed, err := setProbes(ctx, s, fitted[c])
		if err != nil {
			return fail(fmt.Errorf("set probes for %s: %w", c, err))
		}
		fitted[c] = placed
		observed += len(placed.Probes)
	}
	// 起動の記録では、続くコンポーネントで観測できることがあるので始める。
	if observed == 0 && len(header.Startup) == 0 {
		return fail(fmt.Errorf("record trace: the tracer can observe none of the probes: %w", newNotObservedError(allUnreadParts(fitted), nil)))
	}
	components := componentsOf(all)
	for _, c := range components {
		s, err := r.attachNet(ctx, c)
		if err != nil {
			return fail(err)
		}
		if s != nil {
			nets = append(nets, s)
		}
	}
	header = r.withUnobserved(ctx, header, all, fitted)
	id, err := r.store.Create(ctx, header)
	if err != nil {
		return fail(fmt.Errorf("create trace: %w", err))
	}
	if r.net != nil && len(nets) == 0 {
		r.onError(fmt.Errorf("record trace %s: net observer attached to none of %v: %w", id, components, domain.ErrNotFound))
	}

	rec := &Recording{
		r: r, id: id, object: header.Object, startup: len(header.Startup) > 0, in: make(chan recorded), kinds: kinds,
		unread:   map[domain.ComponentName][]unreadPart{},
		declared: header.Unplaced, unplaced: map[domain.ComponentName][]domain.UnplacedProbe{},
		captures: r.startCaptures(ctx, targets),
		idle:     make(chan struct{}), attached: make(chan struct{}, 1),
		done: make(chan struct{}), stepped: make(chan struct{}, 1),
	}
	rec.mu.Lock()
	for i, s := range sessions {
		rec.addLocked(s, plans[i].target)
	}
	for c, f := range fitted {
		rec.newUnreadLocked(c, f)
	}
	for _, s := range nets {
		rec.addNetLocked(s)
	}
	rec.mu.Unlock()
	go rec.write(context.WithoutCancel(ctx), rec.in)
	return rec, nil
}

// Attach は、記録の途中に target のプロセスへ追跡を取り付け、そのイベントも同じトレースに足す。記録の途中に
// 起動し直したコンポーネント（#124）の新しいプロセスを追い続けるのに使う。観測する箇所の定義がなければ何もしない。
//
// どのセッションのイベントも終わったあと（Idle）でも、Stop を始めるまでは取り付ける（古いプロセスが終わってから
// 新しいプロセスができるため）。Stop を始めたあとは取り付けず、domain.ErrTraceFinished を返す。定義の取得、
// 取り付け、観測する箇所の設定に失敗したら、取り付けたものを外してエラーを返す（記録は続ける）。追跡の方式が断った定義は
// それだけを外し、完了するときにトレースに残す（TraceResult.Unplaced）。
// 同じプロセス（コンポーネントと PID）に、イベントの終わっていないセッションがもうあれば何もしない（Reload と
// 起動し直しの知らせが重なっても、二重に取り付けない）。
func (rec *Recording) Attach(ctx context.Context, t Target) error {
	rec.reloadMu.Lock()
	defer rec.reloadMu.Unlock()
	_, err := rec.attach(ctx, t)
	return err
}

// attach は Attach の中身。外した値と定義のうち、同じコンポーネントで前に覚えたものにない分も返す（newUnreadLocked）。
func (rec *Recording) attach(ctx context.Context, t Target) (unread []unreadPart, err error) {
	if rec.live(t.Process) != nil {
		return nil, nil
	}
	fitted, err := rec.r.probesFor(ctx, t)
	if err != nil {
		return nil, err
	}
	probes := fitted.Probes
	if len(probes) == 0 {
		return rec.settle(ctx, t, fitted), nil
	}
	if rec.isClosed() {
		return nil, rec.finished()
	}
	s, err := rec.r.tracer.Attach(ctx, t.Process)
	if err != nil {
		return nil, fmt.Errorf("attach to %s (pid %d): %w", t.Process.Component, t.Process.PID, err)
	}
	detach := func(err error) error {
		if derr := s.Detach(context.WithoutCancel(ctx)); derr != nil {
			err = fmt.Errorf("%w (and detach: %w)", err, derr)
		}
		return err
	}
	if fitted, err = setProbes(ctx, s, fitted); err != nil {
		return nil, detach(fmt.Errorf("set probes for %s: %w", t.Process.Component, err))
	}
	unread = rec.settle(ctx, t, fitted)
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.closed {
		return nil, detach(rec.finished())
	}
	rec.setKindsLocked(t.Process.Component, probes)
	rec.addLocked(s, t)
	select {
	case rec.attached <- struct{}{}:
	default:
	}
	return unread, nil
}

// Idle は、どのセッションのイベントも終わったら閉じるチャネルを返す。Attach でセッションが増えると、
// 次に呼んだときは新しい（開いた）チャネルを返す。
func (rec *Recording) Idle() <-chan struct{} {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return rec.idle
}

// Reload は、記録の途中に観測する箇所の定義が変わったとき（#399）、targets のプロセスごとに定義を引き直して反映する。
// 取り付けているプロセスには SetProbes で置き換え（定義がなくなったら空にして観測をやめる）、取り付けていない
// プロセスに定義ができたら Attach で取り付ける。プロセスは止めない。置き換えた定義は、その後に観測したイベントに
// だけ効く（port.TraceSession.SetProbes）。外した箇所の、置き換える前のイベントはステップとして残る。
//
// Stop を始めたあとは何もせず domain.ErrTraceFinished を返す。プロセスごとの失敗は、残りのプロセスを試してから
// まとめて返す（記録は続ける）。SetProbes に失敗したプロセスに残る観測する箇所は決まらない
// （port.TraceSession.SetProbes の決まり）ので、もう一度 Reload する。読む項目がバイナリにない（domain.FitProbes）か、追跡の
// 方式が断ったので新しく外した値か定義があれば、残りを反映したうえで、それを NotObservedError で返す（足した人に、その場で
// 知らせるため）。
func (rec *Recording) Reload(ctx context.Context, targets []Target) error {
	rec.reloadMu.Lock()
	defer rec.reloadMu.Unlock()
	if rec.isClosed() {
		return rec.finished()
	}
	var errs []error
	var unread []unreadPart
	for _, t := range targets {
		parts, err := rec.reload(ctx, t)
		if err != nil {
			errs = append(errs, err)
		}
		unread = append(unread, parts...)
	}
	return notObserved(unread, errors.Join(errs...))
}

// reload は、1つの target の Reload。新しく外した値と定義を返す。
func (rec *Recording) reload(ctx context.Context, t Target) ([]unreadPart, error) {
	fitted, err := rec.r.probesFor(ctx, t)
	if err != nil {
		return nil, err
	}
	probes := fitted.Probes
	b := rec.live(t.Process)
	if b == nil {
		return rec.attach(ctx, t) // 定義がなければ何もしない
	}
	rec.mu.Lock()
	rec.setKindsLocked(t.Process.Component, probes) // イベントより先に種類を覚える
	rec.mu.Unlock()
	if fitted, err = setProbes(ctx, b.s, fitted); err != nil {
		return nil, fmt.Errorf("set probes for %s (pid %d): %w", t.Process.Component, t.Process.PID, err)
	}
	return rec.settle(ctx, t, fitted), nil
}

// NotObservedError は、記録の途中に替えた定義を反映したときに、新しく観測しなくなった定義か、取り出さなくなった値があること。
// domain.ErrInvalidArgument を包む。
type NotObservedError struct {
	// Unplaced は、読む項目がバイナリにないか、追跡の方式が断ったので外した定義。
	Unplaced []domain.UnplacedProbe
	// Missing は、読む項目がバイナリにないので取り出さない値。
	Missing []domain.MissingValue
	// Other は、ほかに反映できなかったものの誤り（取り付けの失敗など）。なければ nil。
	Other error
	text  string
}

func (e *NotObservedError) Error() string {
	if e.Other != nil {
		return e.Other.Error() + "\n" + e.text
	}
	return e.text
}

func (e *NotObservedError) Unwrap() []error {
	if e.Other != nil {
		return []error{e.Other, domain.ErrInvalidArgument}
	}
	return []error{domain.ErrInvalidArgument}
}

// notObserved は、新しく外した値と定義 unread と、ほかの誤り other をまとめた誤りを返す。unread がなければ other を返す。
// 純粋な関数。
func notObserved(unread []unreadPart, other error) error {
	if len(unread) == 0 {
		return other
	}
	return newNotObservedError(unread, other)
}

// newNotObservedError は、外した値と定義 unread と、ほかの誤り other から誤りを作る。domain.ErrInvalidArgument は Unwrap で
// 返し、文には足さない。追跡の方式の理由（domain.UnplacedProbe.Detail）の末尾にもう入っていることがあり、重なるため。
func newNotObservedError(unread []unreadPart, other error) *NotObservedError {
	e := &NotObservedError{Other: other}
	texts := make([]string, len(unread))
	for i, p := range unread {
		texts[i] = fmt.Sprintf("%s: %s", p.component, p.text)
		if p.unplaced != nil {
			e.Unplaced = append(e.Unplaced, *p.unplaced)
		}
		if p.missing != nil {
			e.Missing = append(e.Missing, *p.missing)
		}
	}
	e.text = strings.Join(texts, "; ")
	return e
}

// settle は、記録を始めたあとに t の定義を置いた結果 f の、観測しない定義の移り変わりを覚える（unplaced）。外した値と定義の
// うち、同じコンポーネントで前に覚えたものにない分を返す。
func (rec *Recording) settle(ctx context.Context, t Target, f domain.FittedProbes) []unreadPart {
	at := rec.r.now()
	c := t.Process.Component
	us, err := rec.r.unobserved(ctx, t, f)
	if err != nil {
		rec.r.onError(err)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if err == nil {
		prev, ok := rec.unplaced[c]
		if !ok {
			prev = rec.declared[c]
		}
		rec.unplaced[c] = domain.FollowUnplaced(prev, us, f.Probes, at)
	}
	return rec.newUnreadLocked(c, f)
}

// newUnreadLocked は、component の定義を直した結果 f で外した値と定義を覚え、前に覚えたものにない分を返す。rec.mu を
// 持って呼ぶ。
func (rec *Recording) newUnreadLocked(component domain.ComponentName, f domain.FittedProbes) []unreadPart {
	known, now := rec.unread[component], unreadParts(component, f)
	rec.unread[component] = now
	return slices.DeleteFunc(slices.Clone(now), func(p unreadPart) bool {
		return slices.ContainsFunc(known, p.same)
	})
}

// setProbes は、s に f の定義を置き、追跡の方式が断った定義を f.Probes から f.Unplaced に移して返す。
func setProbes(ctx context.Context, s port.TraceSession, f domain.FittedProbes) (domain.FittedProbes, error) {
	rejected, err := s.SetProbes(ctx, f.Probes)
	if err != nil {
		return domain.FittedProbes{}, err
	}
	accepted, unplaced := domain.SplitRejected(f.Probes, rejected)
	f.Probes, f.Unplaced = accepted, slices.Concat(f.Unplaced, unplaced)
	return f, nil
}

// allUnreadParts は、すべてのコンポーネントの外した値と定義を、コンポーネントの名前の順に並べて返す。純粋な関数。
func allUnreadParts(fitted map[domain.ComponentName]domain.FittedProbes) []unreadPart {
	var parts []unreadPart
	for _, c := range slices.Sorted(maps.Keys(fitted)) {
		parts = append(parts, unreadParts(c, fitted[c])...)
	}
	return parts
}

// changedUnplaced は、観測しない定義の移り変わり unplaced のうち、declared から変わったコンポーネントの分を返す。変わったものが
// なければ nil。純粋な関数。
func changedUnplaced(declared, unplaced map[domain.ComponentName][]domain.UnplacedProbe) map[domain.ComponentName][]domain.UnplacedProbe {
	same := func(a, b domain.UnplacedProbe) bool {
		return a.Probe.ID == b.Probe.ID && a.Reason == b.Reason && a.Detail == b.Detail && slices.Equal(a.Lines, b.Lines) &&
			slices.Equal(a.Variables, b.Variables) && a.Since.Equal(b.Since) && a.Until.Equal(b.Until)
	}
	var out map[domain.ComponentName][]domain.UnplacedProbe
	for c, us := range unplaced {
		if slices.EqualFunc(declared[c], us, same) {
			continue
		}
		if out == nil {
			out = map[domain.ComponentName][]domain.UnplacedProbe{}
		}
		out[c] = us
	}
	return out
}

// unreadPart は、読む項目がバイナリにないか、追跡の方式が断ったので外した、1つの定義（unplaced）か値（missing）と、その説明の文。
type unreadPart struct {
	component domain.ComponentName
	text      string
	unplaced  *domain.UnplacedProbe
	missing   *domain.MissingValue
}

// same は、p が、前に知らせた k と同じものか。同じ誤りのままでも、定義を直して置き直したら、まだ観測できないことを知らせる
// ために、違うものとみなす。
func (p unreadPart) same(k unreadPart) bool {
	return p.text == k.text && (p.unplaced == nil || k.unplaced == nil || reflect.DeepEqual(p.unplaced.Probe, k.unplaced.Probe))
}

// unreadParts は、component の定義を直した結果 f で外した値と定義を返す。純粋な関数。
func unreadParts(component domain.ComponentName, f domain.FittedProbes) []unreadPart {
	out := make([]unreadPart, 0, len(f.Missing)+len(f.Unplaced))
	for _, m := range f.Missing {
		text := fmt.Sprintf("probe %q does not read %q: the binary has no %s", m.Probe, m.Name, m.Expr)
		out = append(out, unreadPart{component: component, text: text, missing: &m})
	}
	for _, u := range f.Unplaced {
		text := fmt.Sprintf("probe %q is not placed: the binary has no %s", u.Probe.ID, strings.Join(u.Variables, ", "))
		if u.Reason == domain.UnplacedRejected {
			text = fmt.Sprintf("probe %q is not observed: %s", u.Probe.ID, u.Detail)
		}
		out = append(out, unreadPart{component: component, text: text, unplaced: &u})
	}
	return out
}

// live は、p に取り付けていて、イベントがまだ終わっていないセッションを返す。なければ nil。
func (rec *Recording) live(p domain.Process) *boundSession {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	for _, b := range rec.sessions {
		if !b.ended && b.target.Process.Component == p.Component && b.target.Process.PID == p.PID {
			return b
		}
	}
	return nil
}

// MarkRestart は、記録の途中にコンポーネントを起動し直したマークをトレースに足す。完了したトレースには
// domain.ErrTraceFinished を返す（TraceStore.AppendRestart の誤り）。
func (rec *Recording) MarkRestart(ctx context.Context, mark domain.RestartMark) error {
	if err := rec.r.store.AppendRestart(ctx, rec.id, mark); err != nil {
		return fmt.Errorf("mark restart of %s in trace %s: %w", mark.Component, rec.id, err)
	}
	return nil
}

func (rec *Recording) finished() error {
	return fmt.Errorf("trace %s: %w", rec.id, domain.ErrTraceFinished)
}

func (rec *Recording) isClosed() bool {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return rec.closed
}

// boundSession は、取り付けたセッションと、その対象。ended は、セッションのイベントが終わったこと（rec.mu で守る）。
type boundSession struct {
	s      port.TraceSession
	target Target
	ended  bool
}

// setKindsLocked は、観測する箇所ごとのステップの種類を覚える。rec.mu を持って呼ぶ。外した箇所の種類は消さない
// （外す前に届いたイベントが、まだ書き手に渡っていないことがある）。
func (rec *Recording) setKindsLocked(component domain.ComponentName, probes []domain.Probe) {
	for _, p := range probes {
		rec.kinds[probeRef{component, p.ID}] = p.StepKind
	}
}

// addLocked は、セッションを足し、そのイベントを in に流す読み手を始める。rec.mu を持って呼ぶ。最後の読み手が
// 読み終えたら、Stop を始めていれば in を閉じ、そうでなければ idle を閉じる。
func (rec *Recording) addLocked(s port.TraceSession, t Target) {
	select {
	case <-rec.idle: // どのセッションのイベントも終わったあとに足すので、開いたチャネルに替える。
		rec.idle = make(chan struct{})
	default:
	}
	b := &boundSession{s: s, target: t}
	rec.sessions = append(rec.sessions, b)
	rec.readers++
	go func() {
		for e := range s.Events() {
			rec.in <- tracerRecord(e, t.Process.Component)
		}
		rec.mu.Lock()
		defer rec.mu.Unlock()
		b.ended = true
		rec.readers--
		if rec.readers > 0 {
			return
		}
		if !rec.closed {
			close(rec.idle)
		}
		rec.closeInIfDrainedLocked()
	}()
}

// addNetLocked は、接続の観測を足し、その観測を in に流す読み手を始める。rec.mu を持って呼ぶ。
func (rec *Recording) addNetLocked(s port.NetSession) {
	rec.nets = append(rec.nets, s)
	rec.netReaders++
	go func() {
		for e := range s.Events() {
			rec.in <- netRecord(e)
		}
		rec.mu.Lock()
		defer rec.mu.Unlock()
		rec.netReaders--
		rec.closeInIfDrainedLocked()
	}()
}

// closeInIfDrainedLocked は、Stop を始めていて、どの読み手も読み終えていれば in を閉じる。rec.mu を持って呼ぶ。
func (rec *Recording) closeInIfDrainedLocked() {
	if rec.closed && rec.readers == 0 && rec.netReaders == 0 {
		rec.closeInLocked()
	}
}

// closeInLocked は、まだ閉じていなければ in を閉じる。rec.mu を持って呼ぶ。
func (rec *Recording) closeInLocked() {
	if !rec.inClosed {
		rec.inClosed = true
		close(rec.in)
	}
}

// kind は、イベントの観測する箇所のステップの種類を返す。
func (rec *Recording) kind(e domain.Event) string {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return rec.kinds[probeRef{e.Component, e.Probe}]
}

// probeRef は、コンポーネントの中の観測する箇所。観測する箇所の ID はコンポーネントの中でだけ一意。
type probeRef struct {
	component domain.ComponentName
	probe     domain.ProbeID
}

// write は、届いたものを保存先に足す。イベントはステップに、アクセスはトレースのアクセスに、捨てた数の知らせは
// トレースの捨てた数の知らせにする。ID は届いた順に、どれにも1つの並びで振る。保存に失敗したら、以降は保存せずに
// 読み捨てる（追跡の方式を詰まらせない）。失敗は Stop が返す。アクセスは静かな時間を測るときのステップに数えない
// （送信と関係なく届きうるので）。
func (rec *Recording) write(ctx context.Context, in <-chan recorded) {
	defer close(rec.done)
	for r := range in {
		if rec.writeErr != nil {
			continue
		}
		rec.written++
		id := domain.StepID("s" + strconv.Itoa(rec.written))
		switch {
		case r.lost != nil:
			rec.writeErr = rec.writeLoss(ctx, id, *r.lost)
		case r.observed.Access != nil:
			rec.writeErr = rec.writeAccess(ctx, id, *r.observed)
		default:
			rec.writeErr = rec.writeEvent(ctx, id, *r.observed)
		}
	}
}

// writeEvent は、イベントをステップにして足す。
func (rec *Recording) writeEvent(ctx context.Context, id domain.StepID, o domain.Observation) error {
	e := *o.Event
	step, values := newStep(rec.r.rules, id, e, rec.kind(e))
	if err := rec.r.store.AppendStep(ctx, rec.id, step, values); err != nil {
		return fmt.Errorf("append step %s: %w", id, err)
	}
	rec.observed = append(rec.observed, o)
	rec.ids = append(rec.ids, id)
	rec.stepWritten(ctx, step)
	return nil
}

// writeAccess は、アクセスをトレースのアクセスにして足す。
func (rec *Recording) writeAccess(ctx context.Context, id domain.StepID, o domain.Observation) error {
	if err := rec.r.store.AppendAccess(ctx, rec.id, domain.TraceAccess{ID: id, Access: *o.Access}); err != nil {
		return fmt.Errorf("append access %s: %w", id, err)
	}
	rec.observed = append(rec.observed, o)
	rec.ids = append(rec.ids, id)
	return nil
}

// writeLoss は、捨てた数の知らせを、トレースの捨てた数の知らせにして足す。観測ではないので、関連付けには渡さない。
// 静かな時間を測るときは、ステップと同じく数える（追跡の方式が動いていることを表すので）。
func (rec *Recording) writeLoss(ctx context.Context, id domain.StepID, l domain.LostEvents) error {
	loss := domain.TraceLoss{ID: id, Lost: l}
	if err := rec.r.store.AppendLoss(ctx, rec.id, loss); err != nil {
		return fmt.Errorf("append lost events %s: %w", id, err)
	}
	if rec.r.events != nil {
		_ = PublishLoss(ctx, rec.r.events, rec.id, loss)
	}
	rec.signalStepped()
	return nil
}

// stepWritten は、保存したステップを UI に配信し、静かな時間を測る側に知らせる。
func (rec *Recording) stepWritten(ctx context.Context, step domain.Step) {
	rec.publish(ctx, step)
	rec.signalStepped()
}

// signalStepped は、静かな時間を測る側に、保存したことを空いていれば知らせる。
func (rec *Recording) signalStepped() {
	select {
	case rec.stepped <- struct{}{}:
	default:
	}
}

// componentsOf は、targets のコンポーネントを、重ねずに最初に出た順で返す。
func componentsOf(targets []Target) []domain.ComponentName {
	var cs []domain.ComponentName
	for _, t := range targets {
		if c := t.Process.Component; !slices.Contains(cs, c) {
			cs = append(cs, c)
		}
	}
	return cs
}

// attachNet は、コンポーネントに接続の観測を取り付ける。RecorderConfig.Net がないとき、取り付ける先がない
// （domain.ErrNotFound）ときは nil を返す。
func (r *Recorder) attachNet(ctx context.Context, c domain.ComponentName) (port.NetSession, error) {
	if r.net == nil {
		return nil, nil
	}
	s, err := r.net.Attach(ctx, c)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("attach net observer to %s: %w", c, err)
	}
	return s, nil
}

// recorded は、記録の書き手（write）に届くもの。観測（ステップになるイベントかアクセス）と、捨てた数の知らせの
// どちらか1つだけを持つ。捨てた数の知らせは観測ではないので、関連付けのルールには渡さない。
type recorded struct {
	observed *domain.Observation
	lost     *domain.LostEvents
}

func observedRecord(o domain.Observation) recorded { return recorded{observed: &o} }
func lostRecord(l domain.LostEvents) recorded      { return recorded{lost: &l} }

// tracerRecord は、追跡が流したものを、書き手に渡すものにする。決まり（domain.TracerEvent.Validate）を満たさない
// ものは、黙って捨てずに、取り付けたコンポーネント component の1件の知らせにする。
func tracerRecord(e domain.TracerEvent, component domain.ComponentName) recorded {
	switch {
	case e.Validate() != nil:
		return lostRecord(domain.LostEvents{Component: component, Count: 1})
	case e.Lost != nil:
		return lostRecord(*e.Lost)
	}
	return observedRecord(domain.ObservedEvent(*e.Event))
}

// netRecord は、接続の観測が流したものを、書き手に渡すものにする。決まり（domain.NetEvent.Validate）を満たさない
// ものも、黙って捨てずに1件の知らせにする。
func netRecord(e domain.NetEvent) recorded {
	switch {
	case e.Validate() != nil:
		c, t := netEventOrigin(e)
		return lostRecord(domain.LostEvents{Component: c, Time: t, Count: 1})
	case e.Access != nil:
		return observedRecord(domain.ObservedAccess(*e.Access))
	}
	return lostRecord(*e.Lost)
}

// netEventOrigin は、NetEvent が持つほうのコンポーネントと時刻を返す。どちらも持たなければゼロ値を返す。
func netEventOrigin(e domain.NetEvent) (domain.ComponentName, time.Time) {
	switch {
	case e.Access != nil:
		return e.Access.Component, e.Access.Time
	case e.Lost != nil:
		return e.Lost.Component, e.Lost.Time
	}
	return "", time.Time{}
}

// recordedEvents は、記録した観測のうちイベントと、その ID を、同じ並びで返す。
func recordedEvents(obs []domain.Observation, ids []domain.StepID) ([]domain.Event, []domain.StepID) {
	var events []domain.Event
	var eventIDs []domain.StepID
	for i, o := range obs {
		if o.Event != nil {
			events = append(events, *o.Event)
			eventIDs = append(eventIDs, ids[i])
		}
	}
	return events, eventIDs
}

// accessMask は、観測ごとに Service へのアクセスかを返す（narrow に渡す）。
func accessMask(obs []domain.Observation) []bool {
	out := make([]bool, len(obs))
	for i, o := range obs {
		out[i] = o.Access != nil
	}
	return out
}

// publish は、保存したステップを UI に配信する。配信の失敗は記録を止めない（配信は表示のためで、ステップは
// 保存先にあるので、UI は TraceService で読み直せる）。
func (rec *Recording) publish(ctx context.Context, step domain.Step) {
	if rec.r.events == nil {
		return
	}
	_ = PublishStep(ctx, rec.r.events, rec.id, step)
}

// newStep はイベントからステップを作る。
func newStep(rules []port.CorrelationRule, id domain.StepID, e domain.Event, kind string) (domain.Step, domain.StepValues) {
	return domain.Step{
		ID:        id,
		Probe:     e.Probe,
		Component: e.Component,
		Kind:      kind,
		Function:  e.Function,
		Goroutine: e.Goroutine,
		Time:      e.Time,
		Stack:     slices.Clone(e.Stack),
		Keys:      correlationKeys(rules, e),
	}, domain.StepValues{Frames: slices.Clone(e.Values)}
}

// correlationKeys は、どれかの関連付けのルールがイベントから取り出したキーを、重ねずに、ルールの順に返す。
func correlationKeys(rules []port.CorrelationRule, e domain.Event) []domain.CorrelationKey {
	var keys []domain.CorrelationKey
	for _, rule := range rules {
		for _, k := range rule.Keys(domain.ObservedEvent(e)) {
			if !slices.Contains(keys, k) {
				keys = append(keys, k)
			}
		}
	}
	return keys
}

// observedObjects は、観測ごとに、送信したデータのうち関係するものを返す。アクセスはどのオブジェクトも指さない
// （アクセスは関連付けでたどれたときだけ関係する）。
func observedObjects(ids port.ObjectIdentifier, obs []domain.Observation) [][]domain.ObjectRef {
	out := make([][]domain.ObjectRef, len(obs))
	for i, o := range obs {
		if o.Event != nil {
			out[i] = ids.Objects(*o.Event)
		}
	}
	return out
}

// SetOverhead は、完了するときにトレースに入れる追跡の負荷の計測値を決める（#396）。2回呼べば後の値にする。
// Stop を始めたあとは domain.ErrTraceFinished を返す。
func (rec *Recording) SetOverhead(o domain.Overhead) error {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.closed {
		return fmt.Errorf("set overhead of trace %s: %w", rec.id, domain.ErrTraceFinished)
	}
	rec.overhead = &o
	return nil
}

// setStartError は、完了するときにトレースに入れる、起動の操作の失敗を決める（Tracing.RecordStart）。Stop を始めたあとは
// 何もしない（起動の途中で記録を終えたトレースには、起動がどう終わったかを残さない）。
func (rec *Recording) setStartError(err error) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if !rec.closed {
		rec.startError = err.Error()
	}
}

// Stop は、すべての取り付けを外して残りのイベントを読み終え、ステップどうしの関連付けとまとまりを計算して
// トレースを完了し、完了したトレースを返す。2回目以降は1回目と同じ結果を返す。RecorderConfig.Objects があれば、
// 送信したデータに関係しないステップを TraceResult.Unrelated に記す（ステップは消さない）。起動の記録
// （TraceHeader.Startup）では、送信したデータがないので記さない。
//
// 接続の観測（RecorderConfig.Net）も外し、届いたアクセスを読み終えてから関連付ける。
//
// ステップの保存に失敗していたら、トレースを完了せずにそのエラーを返す（保存できなかったステップを含まない関連付けで
// 完了すると、取りこぼしを隠すことになる）。取り外しに失敗しても、残りのセッションは外し、イベントを読み終えて
// トレースを完了してから、取り外しのエラーを返す。スナップショットの取り付けも、追跡を外したあとに外し、届いたマークを
// TraceResult.Captures と CaptureSkips に入れる（外すのに失敗したときも、取り外しのエラーと同じく扱う）。
func (rec *Recording) Stop(ctx context.Context) (domain.Trace, error) {
	rec.stopOnce.Do(func() { rec.trace, rec.stopErr = rec.stop(ctx) })
	return rec.trace, rec.stopErr
}

func (rec *Recording) stop(ctx context.Context) (domain.Trace, error) {
	rec.mu.Lock()
	rec.closed = true
	rec.closeInIfDrainedLocked()
	sessions := slices.Clone(rec.sessions)
	nets := slices.Clone(rec.nets)
	overhead, startError := rec.overhead, rec.startError
	unplaced := changedUnplaced(rec.declared, rec.unplaced)
	rec.mu.Unlock()
	var detachErr error
	for _, b := range sessions {
		if err := b.s.Detach(ctx); err != nil {
			detachErr = errors.Join(detachErr, fmt.Errorf("detach: %w", err))
		}
	}
	for _, s := range nets {
		if err := s.Detach(ctx); err != nil {
			detachErr = errors.Join(detachErr, fmt.Errorf("detach net observer: %w", err))
		}
	}
	if err := rec.captures.close(ctx); err != nil {
		detachErr = errors.Join(detachErr, err)
	}
	select {
	case <-rec.done:
	case <-ctx.Done():
		return domain.Trace{}, errors.Join(detachErr, ctx.Err())
	}
	if rec.writeErr != nil {
		return domain.Trace{}, errors.Join(detachErr, rec.writeErr)
	}
	result := correlate(rec.r.rules, rec.observed, rec.ids)
	events, eventIDs := recordedEvents(rec.observed, rec.ids)
	if rec.r.objects != nil && !rec.startup {
		result = narrow(startObject(rec.object, events, rec.r.objects.Created), accessMask(rec.observed), rec.ids, observedObjects(rec.r.objects, rec.observed), result)
	}
	result.Captures, result.CaptureSkips = linkCaptureMarks(rec.captures.marks, rec.captures.skips, linkSteps(events, eventIDs))
	result.Overhead = overhead
	result.StartError = startError
	result.Unplaced = unplaced
	result.FinishedAt = rec.r.now()
	if err := rec.r.store.Finish(ctx, rec.id, result); err != nil {
		return domain.Trace{}, errors.Join(detachErr, fmt.Errorf("finish trace %s: %w", rec.id, err))
	}
	t, err := rec.r.store.Get(ctx, rec.id)
	if err != nil {
		return domain.Trace{}, errors.Join(detachErr, fmt.Errorf("get trace %s: %w", rec.id, err))
	}
	return t, detachErr
}
