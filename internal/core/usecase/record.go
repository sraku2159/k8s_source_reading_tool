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
	// EditedLines は、書き換えのバージョンを重ねてビルドしたプロセス（Target.Edit）で、行の観測をバージョンの中身の行に移す。
	// バージョンで書き換えた行と消した行の観測は付けない。nil なら移さない（バージョンで行がずれたファイルでは違う行に付く）。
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
	// Captures か DetailedFunctions が nil ならスナップショットを取らない。スナップショットのアタッチや計画に失敗しても記録は止めない
	// （TraceResult.CaptureSkips にスナップショットを取らなかったマークを残す）。
	Captures port.Captures
	// Net は、Service へのアクセスなど宛先が書き換わった接続を観測する実装（docs/decisions/0030-service-access-events.md）。
	// nil なら観測しない。Start のときに、記録の対象（Start の targets）のコンポーネントすべてにアタッチする。関数の観測する
	// 箇所の定義があるかとは関係なくアタッチする（#668）。アタッチする先のないコンポーネント（domain.ErrNotFound）は飛ばす。
	// どのコンポーネントにも付かなかったら OnError で知らせる。観測したアクセスは TraceStore.AppendAccess で足し、
	// ステップと同じ ID の並びで関連付けのルールに渡す。
	Net port.NetObserver
	// OnError は、記録は続けるが知らせたいエラーを受け取る。いまは、Net があるのにどのコンポーネントにも接続の観測が
	// 付かなかったとき（domain.ErrNotFound を包んだエラー）に呼ぶ。nil なら捨てる。
	OnError func(error)
	// DetailedFunctions は、詳しく記録する関数の一覧。Start のときに1回だけ読み、記録のあいだはその一覧を使う。
	DetailedFunctions DetailedFunctionLister
	// CaptureBudget は、コンポーネントのコンテナごとに残すスナップショットの大きさの合計（domain.CaptureDiskUsage）の上限（バイト）。
	// 0 なら DefaultCaptureBudget。負なら error。
	CaptureBudget int64
	// ReadCaptureBudget は、CaptureBudget を、記録を始めるたびに返す。nil なら、CaptureBudget の値を使い続ける。
	ReadCaptureBudget func() int64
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
	captureBudget func() int64

	// left は、記録を終えるときに外せなかったアタッチ。次の記録を始めるときに外し直す。
	left leftAttachments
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
		captureBudget: readBudget(cfg.ReadCaptureBudget, budget),
	}, nil
}

// probesFor は、t のプロセスに付ける観測する箇所の定義を Probes に入れて返す。ビルドしたバイナリにない項目を読む値は
// 除く（fit）。ビルドに書き換えのバージョンを重ねていれば、行の観測をバージョンの中身の行に移し、バージョンで書き換えた行と消した行の観測は除く
// （EditedProbeLines）。detailed の関数を観測する定義は、値をすべて読む（withDetailedFunctions）。
func (r *Recorder) probesFor(ctx context.Context, t Target, detailed []domain.DetailedFunction) (domain.FittedProbes, error) {
	fitted, err := r.fit(ctx, t)
	if err != nil {
		return domain.FittedProbes{}, err
	}
	moved, _, err := r.lines.Move(ctx, t.Source, t.Edit, fitted.Probes)
	if err != nil {
		return domain.FittedProbes{}, fmt.Errorf("probes for %s: %w", t.Process.Component, err)
	}
	fitted.Probes = withDetailedFunctions(moved, t.Process.Component, detailed)
	return fitted, nil
}

// detailedFunctions は、いま指定されている詳しく記録する関数の一覧を返す。
func (r *Recorder) detailedFunctions() []domain.DetailedFunction {
	if r.detailed == nil {
		return nil
	}
	return r.detailed.List()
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
// 引けなくても、後のものはエラーと一緒に返す。
func (r *Recorder) unobserved(ctx context.Context, t Target, f domain.FittedProbes) ([]domain.UnplacedProbe, error) {
	us, err := r.probes.UnplacedFor(ctx, t.Process.Component, t.Source)
	if err != nil {
		return f.Unplaced, fmt.Errorf("unplaced probes for %s: %w", t.Process.Component, err)
	}
	return slices.Concat(us, f.Unplaced), nil
}

// withDetailedFunctions は、probes のうち、component の詳しく記録する関数の中を観測する定義の Detail を
// domain.DetailFull にした新しいスライスを返す。Tracer はその観測で値をディープコピーする（#598）。probes は書き換えない。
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
	// Edit は、プロセスのビルドに重ねた書き換えのバージョン（BuildSource.Edit）。重ねていなければ空。
	Edit domain.EditVersionID
}

// Recording は記録の途中のトレース。Recorder.Start が返す。
type Recording struct {
	r      *Recorder
	id     domain.TraceID
	object domain.SubmittedObject
	// startup は、起動の記録（domain.TraceHeader.Startup）か。送信したデータに関係する処理に絞らない。
	startup bool
	// detailed は、記録を始めたときの、詳しく記録する関数の一覧。記録の途中に指定を変えても、アタッチし直したり定義を置き直したり
	// するときはこの一覧を使う（指定は次の記録から効く。DetailedFunctions）。
	detailed []domain.DetailedFunction
	// captureBudget は、記録を始めたときの、残すスナップショットの大きさの上限（RecorderConfig.ReadCaptureBudget）。
	captureBudget int64
	// exited は、トレースの見出しに書いた、記録を始めたときにプロセスが終わっていたコンポーネント（domain.TraceHeader.Exited）。
	exited []domain.ComponentName
	// in は、すべてのセッションが流したもの（追跡のイベント、接続の観測のアクセス、捨てた数の通知）を書き手に
	// 渡す。Stop を始め、読み手がいなくなったら閉じる。
	in chan recorded

	// reloadMu は、Reload を1つずつにする（定義を引いてから SetProbes するまでに、別の Reload が古い定義で
	// 上書きしないため）。mu より先に取る。
	reloadMu sync.Mutex
	// skipped は、記録を始めたときにプロセスが終わっていたので飛ばし、まだアタッチしていないコンポーネントの、最後に引いた定義。reloadMu
	// で守る。
	skipped map[domain.ComponentName][]domain.Probe

	// mu は、下のフィールドを守る。記録の途中に Attach でセッションが増える。
	mu       sync.Mutex
	sessions []*boundSession
	// roles は、観測する箇所ごとの、イベントの扱い（ステップの種類と、ステップにせず値を渡す相手）。
	roles map[probeRef]probeRole
	// unread は、コンポーネントごとの、最後に観測する箇所を置いたときに外した値と定義。Reload は、これにないものだけをエラーで
	// 知らせる。
	unread map[domain.ComponentName][]unreadPart
	// declared は、トレースの見出しに書いた、観測しない定義。unplaced は、記録を始めたあとの Attach か Reload で置き直した
	// コンポーネントの、観測しない定義の移り変わり（domain.FollowUnplaced）で、declared から変わったコンポーネントの分を、完了
	// するときにトレースに入れる（TraceResult.Unplaced）。
	declared, unplaced map[domain.ComponentName][]domain.UnplacedProbe
	// readers は、イベントを読み終えていない追跡のセッションの数。
	readers int
	// nets は、Start でアタッチした接続の観測。netReaders は、そのうち読み終えていないものの数。接続の観測は記録を
	// 続ける理由にしない（sessionCounts は追跡のセッションだけで決める）が、in を閉じるのは両方を読み終えてから。
	nets       []port.NetSession
	netReaders int
	// sessionsChanged は、sessionCounts の結果が変わりうるたびに、空いていれば1つ送る。
	sessionsChanged chan struct{}
	// excluded は、記録の途中にビルドし直すなどして、ここから先を記録に入れないコンポーネント（exclude）。
	excluded map[domain.ComponentName]bool
	// closed は、Stop を始めたこと。以降は Attach でアタッチしない。inClosed は、in を閉じたこと。
	closed, inClosed bool
	// overhead は、完了するときにトレースに入れる追跡の負荷の計測値（SetOverhead）。
	overhead *domain.Overhead
	// startError は、完了するときにトレースに入れる、起動の操作の失敗（setStartError）。
	startError string
	// submitFailure は、完了するときにトレースに入れる、送信の失敗（setSubmitFailure）。
	submitFailure *domain.SubmitFailure
	// captures は、スナップショットのアタッチと、届いたマーク。sessions と tried は mu で守る。
	captures captureRun

	// done は、すべてのセッションのイベントを読み終えて、書き手が終わったら閉じる。
	done chan struct{}
	// stepped は、書き手がステップを1つ保存するたびに、空いていれば1つ送る（Tracing が静かな時間を測るのに使う）。
	stepped chan struct{}
	// 下のフィールドは書き手だけが書く。done が閉じたあとは誰でも読める。observed と ids は同じ並び（ステップと
	// アクセスを届いた順に並べる）。捨てた数の通知も含め、どれも written で数える1つの ID の空間を共有する。
	observed []domain.Observation
	ids      []domain.StepID
	written  int
	writeErr error
	// carried は、ステップにしない観測（domain.Probe.CarryTo）が取り出した、別の観測のイベントに渡す値。
	carried carriedValues

	stopOnce sync.Once
	trace    domain.Trace
	stopErr  error
	// unfinished は、Stop がトレースを完了できなかったときに、あとで完了するのに要るもの。完了できれば nil。Stop が返ったあとに読む。
	unfinished *unfinishedTrace
}

// ID は記録しているトレースの ID。
func (rec *Recording) ID() domain.TraceID { return rec.id }

// Exited は、記録を始めたときにプロセスが終わっていたので、飛ばして記録を始めたコンポーネントを返す（domain.TraceHeader.Exited）。
func (rec *Recording) Exited() []domain.ComponentName { return slices.Clone(rec.exited) }

// Start は、targets のプロセスごとに観測する箇所を引いて追跡をアタッチし、header でトレースを作って記録を始める。
// 届いたイベントは、届いた順にステップとしてすぐにトレースの保存先に足す（記録の途中でも TraceStore.Get で読める）。
// 捨てた数の通知（domain.TracerEvent.Lost、domain.NetEvent.Lost）も、その位置にトレースの捨てた数の通知として足す。
//
// 観測する箇所の定義がないプロセスには追跡をアタッチしない。どのプロセスにも定義がなければ domain.ErrInvalidArgument を返す。
// 追跡の方式が断った定義（式のエラーなど）は、それだけを外して記録を始め、理由と一緒に見出しに残す（TraceHeader.Unplaced）。
// どの定義も断られたら、起動の記録（TraceHeader.Startup）を除いて、理由を並べた domain.ErrInvalidArgument を返す。
// 追跡の方式が、終わっていると確かめたプロセス（domain.ErrProcessExited）は飛ばし、その名前を見出しに残す（TraceHeader.Exited）。
// 定義のあるプロセスがどれも終わっていれば、domain.ErrComponentNotRunning を返す。
// 接続の観測（RecorderConfig.Net）は、定義があるかと関係なく targets のコンポーネントすべてにアタッチする。
// 定義の取得、アタッチ、観測する箇所の設定、トレースの作成のどれかに失敗したら、アタッチしたものを外し、
// トレースを作らずにエラーを返す（トレースの作成が最後なので、作りかけのトレースは残らない）。
// トレースを作ったあと、詳しく記録する関数があるプロセスにスナップショットのアタッチをする（RecorderConfig.Captures）。
// ctx は準備のあいだだけ使う。記録は Stop を呼ぶまで続ける（ステップの保存には ctx の値だけを引き継ぐ）。
func (r *Recorder) Start(ctx context.Context, header domain.TraceHeader, targets []Target) (*Recording, error) {
	return r.start(ctx, header, targets, targets)
}

// start は Start の中身。all は、記録のあいだにアタッチするすべてのコンポーネント（targets を含む。Tracing.RecordStart）。
// 接続の観測をすべてにアタッチし、置けなかった定義をすべての分だけ見出しに書く。接続の観測はプロセスではなくコンテナの
// ネットワークを見るので、まだ起動していないコンポーネントを含めてよい。
func (r *Recorder) start(ctx context.Context, header domain.TraceHeader, targets, all []Target) (*Recording, error) {
	if err := r.left.detach(ctx); err != nil {
		r.onError(err)
	}
	detailed := r.detailedFunctions()
	fitted := make([]domain.FittedProbes, len(targets))
	for i, t := range targets {
		f, err := r.probesFor(ctx, t, detailed)
		if err != nil {
			return nil, err
		}
		fitted[i] = f
	}
	plan, err := planRecording(targets, all, fitted)
	if err != nil {
		return nil, err
	}
	att, err := r.attachPlan(ctx, plan, len(header.Startup) > 0)
	if err != nil {
		return nil, att.undo(ctx, &r.left, err)
	}
	header = r.withUnobserved(ctx, header, all, att.fitted)
	header.Exited = componentsOf(att.exited)
	id, err := r.store.Create(ctx, header)
	if err != nil {
		return nil, att.undo(ctx, &r.left, fmt.Errorf("create trace: %w", err))
	}
	if r.net != nil && len(att.nets) == 0 {
		r.onError(fmt.Errorf("record trace %s: net observer attached to none of %v: %w", id, plan.components, domain.ErrNotFound))
	}

	rec := &Recording{
		r: r, id: id, object: header.Object, startup: len(header.Startup) > 0, detailed: detailed, in: make(chan recorded), roles: plan.roles,
		captureBudget: r.captureBudget(),
		unread:        map[domain.ComponentName][]unreadPart{},
		exited:        header.Exited,
		skipped:       map[domain.ComponentName][]domain.Probe{},
		excluded:      map[domain.ComponentName]bool{},
		declared:      header.Unplaced, unplaced: map[domain.ComponentName][]domain.UnplacedProbe{},
		sessionsChanged: make(chan struct{}, 1),
		done:            make(chan struct{}), stepped: make(chan struct{}, 1),
	}
	for _, c := range header.Exited {
		rec.skipped[c] = att.fitted[c].Probes
	}
	rec.capture(ctx, without(targets, att.exited))
	rec.mu.Lock()
	for _, t := range att.traces {
		rec.addLocked(t.session, t.target)
	}
	for c, f := range att.fitted {
		rec.newUnreadLocked(c, f)
	}
	for _, s := range att.nets {
		rec.addNetLocked(s)
	}
	rec.mu.Unlock()
	go rec.write(context.WithoutCancel(ctx), rec.in)
	return rec, nil
}

// Attach は、記録の途中に target のプロセスへ追跡をアタッチし、そのイベントも同じトレースに足す。記録の途中に
// 起動し直したコンポーネント（#124）の新しいプロセスを追い続けるのに使う。観測する箇所の定義がなければ何もしない。
//
// どのセッションのイベントも終わったあとでも、Stop を始めるまではアタッチする（古いプロセスが終わってから
// 新しいプロセスができるため）。Stop を始めたあとはアタッチせず、domain.ErrTraceFinished を返す。定義の取得、
// アタッチ、観測する箇所の設定に失敗したら、アタッチしたものを外してエラーを返す（記録は続ける）。追跡の方式が断った定義は
// それだけを外し、完了するときにトレースに残す（TraceResult.Unplaced）。
// 同じプロセス（コンポーネントと PID）に、イベントの終わっていないセッションがもうあれば何もしない（Reload と
// 起動し直しの通知が重なっても、二重にアタッチしない）。
//
// target に詳しく記録する関数があれば、追跡のほかにスナップショットのアタッチもする。取る回数は、同じ記録でもう取った分を引いた
// 残り（capture）。スナップショットのアタッチの失敗は、Start と同じくエラーにせず、取らなかったマークを残す。
//
// 前に exclude したコンポーネントには、何もアタッチしない。
func (rec *Recording) Attach(ctx context.Context, t Target) error {
	rec.reloadMu.Lock()
	defer rec.reloadMu.Unlock()
	if rec.isExcluded(t.Process.Component) {
		return nil
	}
	_, err := rec.attach(ctx, t)
	rec.capture(ctx, []Target{t})
	return err
}

// attachTracing は、スナップショットのアタッチをしない Attach。起動の記録で、続くコンポーネントに使う（Tracing.Starting）。
func (rec *Recording) attachTracing(ctx context.Context, t Target) error {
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
	fitted, err := rec.r.probesFor(ctx, t, rec.detailed)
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
	if fitted, err = setProbes(ctx, s, fitted); err != nil {
		return nil, rec.r.left.detachAfter(ctx, s, fmt.Errorf("set probes for %s: %w", t.Process.Component, err))
	}
	unread = rec.settle(ctx, t, fitted)
	delete(rec.skipped, t.Process.Component)
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.closed {
		return nil, rec.r.left.detachAfter(ctx, s, rec.finished())
	}
	rec.setRolesLocked(t.Process.Component, probes)
	rec.addLocked(s, t)
	rec.signalSessions()
	return unread, nil
}

// sessionCounts は、アタッチしたセッションの数を返す。
func (rec *Recording) sessionCounts() sessionCounts {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	live := map[domain.ComponentName]bool{}
	for _, b := range rec.sessions {
		live[b.target.Process.Component] = live[b.target.Process.Component] || !b.ended
	}
	counts := sessionCounts{attached: len(rec.sessions), live: rec.readers}
	for _, l := range live {
		if !l {
			counts.lost++
		}
	}
	return counts
}

// signalSessions は、sessionCounts の結果が変わりうることを知らせる。
func (rec *Recording) signalSessions() {
	select {
	case rec.sessionsChanged <- struct{}{}:
	default:
	}
}

// Reload は、記録の途中に観測する箇所の定義が変わったとき（#399）、targets のプロセスごとに定義を引き直して反映する。
// アタッチしているプロセスには SetProbes で置き換え（定義がなくなったら空にして観測をやめる）、アタッチしていない
// プロセスに定義ができたら Attach でアタッチする。プロセスは止めない。置き換えた定義は、その後に観測したイベントに
// だけ効く（port.TraceSession.SetProbes）。外した箇所の、置き換える前のイベントはステップとして残る。
//
// Stop を始めたあとは何もせず domain.ErrTraceFinished を返す。プロセスごとの失敗は、残りのプロセスを試してから
// まとめて返す（記録は続ける）。SetProbes に失敗したプロセスに残る観測する箇所は決まらない
// （port.TraceSession.SetProbes の決まり）ので、もう一度 Reload する。読む項目がバイナリにない（domain.FitProbes）か、追跡の
// 方式が断ったので新しく外した値か定義があれば、残りを反映したうえで、それを NotObservedError で返す（足した人に、その場で
// 知らせるため）。記録を始めたときに終わっていたので飛ばしたプロセス（TraceHeader.Exited）は、まだ終わったままなら、その
// コンポーネントの定義が変わったときだけ失敗にする（変えた人に、観測していないことを知らせるため）。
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
	if rec.isExcluded(t.Process.Component) {
		return nil, nil
	}
	fitted, err := rec.r.probesFor(ctx, t, rec.detailed)
	if err != nil {
		return nil, err
	}
	probes := fitted.Probes
	b := rec.live(t.Process)
	if b == nil {
		unread, err := rec.attach(ctx, t) // 定義がなければ何もしない
		if errors.Is(err, domain.ErrProcessExited) && rec.stillSkipped(t.Process.Component, probes) {
			return nil, nil
		}
		return unread, err
	}
	rec.mu.Lock()
	rec.setRolesLocked(t.Process.Component, probes) // イベントより先に扱いを覚える
	rec.mu.Unlock()
	if fitted, err = setProbes(ctx, b.s, fitted); err != nil {
		return nil, fmt.Errorf("set probes for %s (pid %d): %w", t.Process.Component, t.Process.PID, err)
	}
	return rec.settle(ctx, t, fitted), nil
}

// stillSkipped は、c が、記録を始めたときに飛ばしたままで、定義も前に引いたものから変わっていないかを返し、いまの定義 probes を
// 覚える。reloadMu を持って呼ぶ。
func (rec *Recording) stillSkipped(c domain.ComponentName, probes []domain.Probe) bool {
	last, ok := rec.skipped[c]
	if !ok {
		return false
	}
	rec.skipped[c] = probes
	return reflect.DeepEqual(last, probes)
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

// live は、p にアタッチしていて、イベントがまだ終わっていないセッションを返す。なければ nil。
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
// domain.ErrTraceFinished を返す（TraceStore.AppendRestart のエラー）。
func (rec *Recording) MarkRestart(ctx context.Context, mark domain.RestartMark) error {
	if err := rec.r.store.AppendRestart(ctx, rec.id, mark); err != nil {
		return fmt.Errorf("mark restart of %s in trace %s: %w", mark.Component, rec.id, err)
	}
	return nil
}

// exclude は、at に起動し直したプロセス p を、この記録に入れないことにして、そのマーク（domain.RestartUnrecorded）をトレースに
// 足す。そのあと、定義を変えても（Reload）、そのプロセスを起動し直しても（Attach）、アタッチしない。p にもうアタッチしていれば
// （p が追跡の対象になったあとに始めた記録）、何もしない。接続の観測は、プロセスではなくコンテナのネットワークを見るので、続ける。
func (rec *Recording) exclude(ctx context.Context, p domain.Process, at time.Time) error {
	rec.reloadMu.Lock()
	defer rec.reloadMu.Unlock()
	if rec.live(p) != nil {
		return nil
	}
	rec.mu.Lock()
	rec.excluded[p.Component] = true
	rec.mu.Unlock()
	return rec.MarkRestart(ctx, domain.RestartMark{Component: p.Component, At: at, Reason: domain.RestartUnrecorded})
}

func (rec *Recording) isExcluded(component domain.ComponentName) bool {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return rec.excluded[component]
}

func (rec *Recording) finished() error {
	return fmt.Errorf("trace %s: %w", rec.id, domain.ErrTraceFinished)
}

func (rec *Recording) isClosed() bool {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return rec.closed
}

// boundSession は、アタッチしたセッションと、その対象。ended は、セッションのイベントが終わったこと（rec.mu で守る）。
type boundSession struct {
	s      port.TraceSession
	target Target
	ended  bool
}

// setRolesLocked は、観測する箇所ごとのイベントの扱いを覚える。rec.mu を持って呼ぶ。外した箇所の扱いは消さない
// （外す前に届いたイベントが、まだ書き手に渡っていないことがある）。
func (rec *Recording) setRolesLocked(component domain.ComponentName, probes []domain.Probe) {
	for _, p := range probes {
		rec.roles[probeRef{component, p.ID}] = roleOf(p)
	}
}

// addLocked は、セッションを足し、そのイベントを in に流す読み手を始める。rec.mu を持って呼ぶ。最後の読み手が
// 読み終えたら、Stop を始めていれば in を閉じる。
func (rec *Recording) addLocked(s port.TraceSession, t Target) {
	b := &boundSession{s: s, target: t}
	rec.sessions = append(rec.sessions, b)
	rec.readers++
	go func() {
		for e := range s.Events() {
			r := tracerRecord(e, t.Process.Component)
			r.session = b
			rec.in <- r
		}
		rec.mu.Lock()
		defer rec.mu.Unlock()
		b.ended = true
		rec.signalSessions()
		rec.readers--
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

// role は、イベントの観測する箇所の扱いを返す。
func (rec *Recording) role(e domain.Event) probeRole {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return rec.roles[probeRef{e.Component, e.Probe}]
}

// probeRef は、コンポーネントの中の観測する箇所。観測する箇所の ID はコンポーネントの中でだけ一意。
type probeRef struct {
	component domain.ComponentName
	probe     domain.ProbeID
}

// write は、届いたものを保存先に足す。イベントはステップに、アクセスはトレースのアクセスに、捨てた数の通知は
// トレースの捨てた数の通知にする。ID は届いた順に、どれにも1つの並びで振る。保存に失敗したら、以降は保存せずに
// 読み捨てる（追跡の方式を詰まらせない）。失敗は Stop が返す。アクセスは静かな時間を測るときのステップに数えない
// （送信と関係なく届きうるので）。ステップにしない観測（domain.Probe.CarryTo）のイベントは、保存せず、ID も振らずに、
// 取り出した値を、渡す相手のイベントのために覚える。
func (rec *Recording) write(ctx context.Context, in <-chan recorded) {
	defer close(rec.done)
	for r := range in {
		if rec.writeErr != nil {
			continue
		}
		if rec.hold(r) {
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
			rec.writeErr = rec.writeEvent(ctx, id, r.session, *r.observed.Event)
		}
	}
}

// hold は、r がステップにしない観測（domain.Probe.CarryTo）のイベントなら、取り出した値を渡す相手のために覚えて true を返す。
func (rec *Recording) hold(r recorded) bool {
	if r.observed == nil || r.observed.Event == nil {
		return false
	}
	e := *r.observed.Event
	to := rec.role(e).carryTo
	if to == "" {
		return false
	}
	rec.carried.hold(r.session, e, to)
	return true
}

// writeEvent は、セッション s のイベントをステップにして足す。ステップにしない観測がこのイベントのために取り出した値があれば、
// 先に足す。
func (rec *Recording) writeEvent(ctx context.Context, id domain.StepID, s *boundSession, observed domain.Event) error {
	e := rec.carried.give(s, observed)
	o := domain.ObservedEvent(e)
	step, values := newStep(rec.r.rules, id, e, rec.role(e).kind)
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

// writeLoss は、捨てた数の通知を、トレースの捨てた数の通知にして足す。観測ではないので、関連付けには渡さない。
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

// recorded は、記録の書き手（write）に届くもの。観測（ステップになるイベントかアクセス）と、捨てた数の通知の
// どちらか1つだけを observed と lost に持つ。捨てた数の通知は観測ではないので、関連付けのルールには渡さない。
type recorded struct {
	observed *domain.Observation
	lost     *domain.LostEvents
	// session は、イベントを流したセッション。追跡が流したもの（tracerRecord）でだけ埋める。
	session *boundSession
}

func observedRecord(o domain.Observation) recorded { return recorded{observed: &o} }
func lostRecord(l domain.LostEvents) recorded      { return recorded{lost: &l} }

// tracerRecord は、追跡が流したものを、書き手に渡すものにする。決まり（domain.TracerEvent.Validate）を満たさない
// ものは、黙って捨てずに、アタッチしたコンポーネント component の1件の通知にする。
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
// ものも、黙って捨てずに1件の通知にする。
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
		Extracted: extractedValues(e),
	}, domain.StepValues{Frames: slices.Clone(e.Values)}
}

// extractedValues は、イベントの取り出した値のコピーを返す。なければ nil を返す。
func extractedValues(e domain.Event) map[string]string {
	if len(e.Extracted) == 0 {
		return nil
	}
	return maps.Clone(e.Extracted)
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

// setSubmitFailure は、完了するときにトレースに入れる、送信の失敗を決める（Tracing.SubmissionFailed）。Stop を始めたあとは
// 何もしない。
func (rec *Recording) setSubmitFailure(f domain.SubmitFailure) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if !rec.closed {
		rec.submitFailure = &f
	}
}

// resolve は、記録した観測 obs（ids と同じ並び）から、関連付けとまとまりと、送信したオブジェクト object に関係しないステップを
// 決める。RecorderConfig.Objects がないときと、起動の記録（startup）では、関係しないステップを分けない。
func (r *Recorder) resolve(object domain.SubmittedObject, startup bool, obs []domain.Observation, ids []domain.StepID) domain.TraceResult {
	result := correlate(r.rules, obs, ids)
	if r.objects == nil || startup {
		return result
	}
	events, eventIDs := recordedEvents(obs, ids)
	start := startObject(object, events, r.objects.Created)
	result = narrow(start.object, accessMask(obs), ids, observedObjects(r.objects, obs), result)
	result.Origin = start.origin(eventIDs)
	return result
}

// Stop は、すべてデタッチして残りのイベントを読み終え、ステップどうしの関連付けとまとまりを計算して
// トレースを完了し、完了したトレースを返す。2回目以降は1回目と同じ結果を返す。RecorderConfig.Objects があれば、
// 送信したデータに関係しないステップを TraceResult.Unrelated に記す（ステップは消さない）。起動の記録
// （TraceHeader.Startup）では、送信したデータがないので記さない。
//
// 接続の観測（RecorderConfig.Net）も外し、届いたアクセスを読み終えてから関連付ける。
//
// ステップの保存か、トレースの完了に失敗したら、保存できた分だけで、途中で終わったトレースとして完了し
// （domain.TraceResult.Interrupted。取りこぼしを隠さないため）、そのエラーを返す。それもできなければ（ディスクの空きがないなど）、
// トレースは記録の途中のまま残り、Tracing がもう一度試す（Tracing.RetryUnfinished）。取り外しに失敗しても、残りのセッションは外し、イベントを読み終えて
// トレースを完了してから、取り外しのエラーを返す。スナップショットのアタッチも、追跡を外したあとに外し、届いたマークを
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
	captureSessions := slices.Clone(rec.captures.sessions)
	known := knownOutcome{
		overhead: rec.overhead, startError: rec.startError, submitFailure: rec.submitFailure,
		unplaced: changedUnplaced(rec.declared, rec.unplaced),
	}
	rec.mu.Unlock()
	var detachErr error
	for _, b := range sessions {
		if err := b.s.Detach(ctx); err != nil {
			rec.r.left.add(b.s)
			detachErr = errors.Join(detachErr, fmt.Errorf("detach: %w", err))
		}
	}
	for _, s := range nets {
		if err := s.Detach(ctx); err != nil {
			rec.r.left.add(s)
			detachErr = errors.Join(detachErr, fmt.Errorf("detach net observer: %w", err))
		}
	}
	if err := rec.captures.close(ctx, captureSessions, &rec.r.left); err != nil {
		detachErr = errors.Join(detachErr, err)
	}
	select {
	case <-rec.done:
	case <-ctx.Done():
		return domain.Trace{}, errors.Join(detachErr, ctx.Err())
	}
	known.captures, known.captureSkips = rec.captures.result()
	if rec.writeErr != nil {
		return domain.Trace{}, errors.Join(detachErr, rec.interrupt(ctx, known, rec.writeErr))
	}
	events, eventIDs := recordedEvents(rec.observed, rec.ids)
	result := known.addTo(rec.r.resolve(rec.object, rec.startup, rec.observed, rec.ids), linkSteps(events, eventIDs))
	result.FinishedAt = rec.r.now()
	if err := rec.r.store.Finish(ctx, rec.id, result); err != nil {
		return domain.Trace{}, errors.Join(detachErr, rec.interrupt(ctx, known, fmt.Errorf("finish trace %s: %w", rec.id, err)))
	}
	t, err := rec.r.store.Get(ctx, rec.id)
	if err != nil {
		return domain.Trace{}, errors.Join(detachErr, fmt.Errorf("get trace %s: %w", rec.id, err))
	}
	return t, detachErr
}

// interrupt は、cause で最後まで保存できなかったトレースを、保存できた分と known だけで、途中で終わったものとして完了する。それも
// できなければ、あとで完了できるように rec.unfinished に残し、そのエラーを cause に足して返す。
func (rec *Recording) interrupt(ctx context.Context, known knownOutcome, cause error) error {
	u := unfinishedTrace{id: rec.id, known: known}
	if err := rec.r.finishInterrupted(ctx, u); err != nil {
		rec.unfinished = &u
		return errors.Join(cause, err)
	}
	return cause
}
