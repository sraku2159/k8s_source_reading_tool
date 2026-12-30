package usecase

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

const (
	// DefaultSettlePeriod は、関係するオブジェクトの変更がこの時間届かなければ、送信した処理が落ち着いたとみなす時間。
	// Tracing の静かな時間（DefaultQuietPeriod）より短くし、追跡ありの回を測り終える前に記録が終わらないようにする。
	DefaultSettlePeriod = 3 * time.Second
	// DefaultSettleLimit は、1回の送信が落ち着くのを待つ上限。
	DefaultSettleLimit = time.Minute
	// overheadCleanupLimit は、測定に失敗したあと、作ったオブジェクトを1つ消すのを待つ上限。測定を取り消されたあと（バックエンドを
	// 終えるときなど）でも消すので、取り消しとは別に決める。
	overheadCleanupLimit = 10 * time.Second
)

// OverheadRecording は、追跡ありの回を記録する interface。*Tracing が満たす。
type OverheadRecording interface {
	Current() (domain.TraceID, bool)
	// StartHeld は、Stop を呼ぶまで静かな時間や上限の時間では終えない記録を始める（Tracing.StartHeld）。
	// 15組の測定は Tracing の上限の時間（DefaultMaxDuration）より長くかかる。
	StartHeld(ctx context.Context, header domain.TraceHeader) (domain.TraceID, error)
	SetOverhead(id domain.TraceID, o domain.Overhead) error
	Stop(ctx context.Context) (domain.Trace, error)
}

// OverheadConfig は OverheadMeter を組み立てる入力。
type OverheadConfig struct {
	Submitter port.ObjectSubmitter
	Watcher   port.ObjectWatcher
	Recording OverheadRecording
	// Settle は、関係するオブジェクトの変更がこの時間届かなければ落ち着いたとみなす時間。0 なら DefaultSettlePeriod。
	// Recording が自分で記録を終える静かな時間より短くする。
	Settle time.Duration
	// Limit は、1回の送信が落ち着くのを待つ上限。0 なら DefaultSettleLimit。
	Limit time.Duration
	// Now は送信を始めた時刻を返す。nil なら time.Now。ObjectWatcher が付ける受け取りの時刻と同じ時計にする。
	Now func() time.Time
}

// OverheadMeter は、追跡なしと追跡ありで同じデータを送り、それぞれ送信から処理が落ち着くまでの時間を測って、
// 追跡ありの回のトレースに残すユースケース（要件の「追跡を有効にした状態と無効にした状態で、同じデータを送信する」、#396）。
//
// 追跡なしの回にはステップがないので、どちらの回も追跡に頼らずに測る（#396 の案B）。送信したオブジェクトと、
// それに関係するオブジェクト（docs/decisions/0016-trace-filtering.md と同じ決まり: 同じ名前か UID、所有者の UID、
// 名前の頭）の変更を ObjectWatcher で受け取り、Settle のあいだ新しい変更が来なくなったら、最後の変更を受け取った
// 時刻を終わりにする。受け取りの遅れはどちらの回にも同じように入る。
type OverheadMeter struct {
	submitter port.ObjectSubmitter
	watcher   port.ObjectWatcher
	recording OverheadRecording
	settle    time.Duration
	limit     time.Duration
	now       func() time.Time
}

// NewOverheadMeter は OverheadMeter を返す。入力に欠けがあれば error を返す。
func NewOverheadMeter(cfg OverheadConfig) (*OverheadMeter, error) {
	switch {
	case cfg.Submitter == nil:
		return nil, errors.New("overhead: missing Submitter")
	case cfg.Watcher == nil:
		return nil, errors.New("overhead: missing Watcher")
	case cfg.Recording == nil:
		return nil, errors.New("overhead: missing Recording")
	case cfg.Settle < 0 || cfg.Limit < 0:
		return nil, fmt.Errorf("overhead: negative duration (settle %s, limit %s)", cfg.Settle, cfg.Limit)
	}
	m := &OverheadMeter{
		submitter: cfg.Submitter,
		watcher:   cfg.Watcher,
		recording: cfg.Recording,
		settle:    cmp.Or(cfg.Settle, DefaultSettlePeriod),
		limit:     cmp.Or(cfg.Limit, DefaultSettleLimit),
		now:       cfg.Now,
	}
	if m.now == nil {
		m.now = time.Now
	}
	return m, nil
}

// OverheadRequest は Measure の入力。
type OverheadRequest struct {
	// Name は、追跡ありの1組目に送るオブジェクトの名前。トレースの見出しになり、測り終えたあとも残す。
	Name string
	// Object は、名前を受け取り、その名前で送るオブジェクトを返す。名前のほかは毎回同じデータにする（種類と
	// namespace が変わると domain.ErrInvalidArgument）。マニフェストに名前を入れるのは呼ぶ側の仕事で、中心の
	// パッケージはマニフェストの形を知らない。
	Object func(name string) (domain.Object, error)
	// Runs は、追跡なしと追跡ありを1回ずつ測る組の数。0 なら DefaultOverheadRuns。
	Runs int
}

const (
	// DefaultOverheadRuns は、組の数を決めないときの数（#396 で本人が決めたデフォルト）。1回ずつの値は毎回の処理の
	// 揺れで大きくばらつくので、組の差の中央値と幅で読む（domain.Overhead.GapSummary）。
	DefaultOverheadRuns = 15
	// MaxOverheadRuns は組の数の上限。1組に落ち着くのを待つ時間が4回（作成と削除を、追跡なしとありで）かかる。
	MaxOverheadRuns = 100
)

// UntracedName は、追跡なしの i 組目（1 から）に送るオブジェクトの名前。頭に付けるのは、名前の頭が同じ
// オブジェクトを関係するとみなす決まり（0016）で、送ったオブジェクトと互いの変更が混ざらないようにするため。
func UntracedName(i int, name string) string { return fmt.Sprintf("untraced-%d-%s", i, name) }

// TracedName は、追跡ありの i 組目（1 から）に送るオブジェクトの名前。1組目は name そのもの。
func TracedName(i int, name string) string {
	if i == 1 {
		return name
	}
	return fmt.Sprintf("traced-%d-%s", i, name)
}

// Measure は、追跡の負荷を測り、追跡ありの回のトレースに残して返す。
//
// 先に追跡なしで req.Runs 回、次に記録を始めて追跡ありで req.Runs 回、オブジェクトを作成して落ち着くまでの時間を
// 測る（追跡を入れたり外したりを組ごとに繰り返すとトレースが組の数だけできるので、なしの回をまとめて先に測る）。
// 測ったオブジェクトは、トレースの見出しにする追跡ありの1組目を除いて削除し、削除が落ち着くのを待ってから次を
// 送る（残ったオブジェクトの処理が次の回に混ざらないように）。追跡ありの2組目からの処理もトレースに入るが、
// 見出しのオブジェクトに関係しないので、取り出しと表示ではデフォルトでは出ない（0016）。i 組目の追跡なしと追跡ありを
// 1組にして domain.NewOverhead に渡す。
//
// 名前が空、組の数が負か MaxOverheadRuns より多い、req.Object がない、返したオブジェクトの名前が違うか種類と
// namespace が組で変わるなら domain.ErrInvalidArgument を返す。すでに記録の途中なら、何も送らずに
// domain.ErrAlreadyExists を返す。追跡ありの回を始めたあとに失敗しても記録は終え、そのトレース（負荷はない）を返す。
//
// 途中で失敗するか ctx が取り消されたら、この測定で作ったオブジェクトを、見出しにするものも含めて消してから返す（同じ名前で測り
// 直せるように）。消せなければ、どれが残っているかをエラーに書く。作る送信がエラーになったものは、同じ名前の別のオブジェクトかも
// しれないので消さない。
func (m *OverheadMeter) Measure(ctx context.Context, req OverheadRequest) (domain.Trace, error) {
	runs := cmp.Or(req.Runs, DefaultOverheadRuns)
	switch {
	case req.Name == "":
		return domain.Trace{}, fmt.Errorf("measure overhead: name is required: %w", domain.ErrInvalidArgument)
	case req.Object == nil:
		return domain.Trace{}, fmt.Errorf("measure overhead: object is required: %w", domain.ErrInvalidArgument)
	case runs < 1 || runs > MaxOverheadRuns:
		return domain.Trace{}, fmt.Errorf("measure overhead: runs %d is out of 1..%d: %w", runs, MaxOverheadRuns, domain.ErrInvalidArgument)
	}
	objs, err := overheadObjects(req, runs)
	if err != nil {
		return domain.Trace{}, err
	}
	if id, ok := m.recording.Current(); ok {
		return domain.Trace{}, fmt.Errorf("measure overhead: trace %s is being recorded: %w", id, domain.ErrAlreadyExists)
	}
	without := make([]time.Duration, runs)
	for i, obj := range objs.untraced {
		if without[i], err = m.measureOnce(ctx, obj, true); err != nil {
			return domain.Trace{}, fmt.Errorf("measure overhead without tracing (run %d): %w", i+1, err)
		}
	}
	head := objs.traced[0]
	id, err := m.recording.StartHeld(ctx, domain.TraceHeader{Object: domain.SubmittedObject{
		GVK: head.GVK, Namespace: head.Namespace, Name: head.Name, Operation: domain.OperationCreate,
	}})
	if err != nil {
		return domain.Trace{}, fmt.Errorf("measure overhead: %w", err)
	}
	headLeft, err := m.measureTraced(ctx, id, objs.traced, without)
	trace, stopErr := m.recording.Stop(ctx)
	if err = errors.Join(err, stopErr); err != nil && headLeft {
		err = m.discard(ctx, head, err)
	}
	return trace, err
}

// measureTraced は、記録の途中に追跡ありの回を測り、without と組にした負荷を id のトレースに入れる。headLeft は、見出しにする
// 1つ目のオブジェクトが残っていること（失敗したときも、それだけは消さずに返す。消した処理をトレースに入れないため、記録を
// 終えてから Measure が消す）。
func (m *OverheadMeter) measureTraced(ctx context.Context, id domain.TraceID, traced []domain.Object, without []time.Duration) (headLeft bool, err error) {
	runs := make([]domain.OverheadRun, len(traced))
	for i, obj := range traced {
		with, err := m.measureOnce(ctx, obj, i > 0)
		if err != nil {
			return headLeft, fmt.Errorf("measure overhead with tracing (run %d): %w", i+1, err)
		}
		headLeft = true
		runs[i] = domain.OverheadRun{WithTracing: with, WithoutTracing: without[i]}
	}
	return headLeft, m.recording.SetOverhead(id, domain.NewOverhead(runs))
}

type overheadObjectSet struct{ untraced, traced []domain.Object }

// overheadObjects は、各組に送るオブジェクトを req.Object で作り、比べられる組かを確かめる。
func overheadObjects(req OverheadRequest, runs int) (overheadObjectSet, error) {
	var set overheadObjectSet
	for i := 1; i <= runs; i++ {
		for _, p := range []struct {
			name string
			dst  *[]domain.Object
		}{{UntracedName(i, req.Name), &set.untraced}, {TracedName(i, req.Name), &set.traced}} {
			obj, err := req.Object(p.name)
			if err != nil {
				return overheadObjectSet{}, fmt.Errorf("measure overhead: object %q: %w", p.name, err)
			}
			if obj.Name != p.name {
				return overheadObjectSet{}, fmt.Errorf("measure overhead: object for %q is named %q: %w", p.name, obj.Name, domain.ErrInvalidArgument)
			}
			*p.dst = append(*p.dst, obj)
		}
	}
	first := set.traced[0]
	for _, obj := range slices.Concat(set.untraced, set.traced) {
		if obj.GVK != first.GVK || obj.Namespace != first.Namespace {
			return overheadObjectSet{}, fmt.Errorf("measure overhead: %s %s/%s and %s %s/%s differ in kind or namespace: %w",
				obj.GVK.Kind, obj.Namespace, obj.Name, first.GVK.Kind, first.Namespace, first.Name, domain.ErrInvalidArgument)
		}
	}
	return set, nil
}

// measureOnce は、obj を作成して落ち着くまでの時間を返す。cleanup なら、続けて obj を削除し、削除が落ち着くまで待つ。作ったあとで
// 失敗したら、cleanup でなくても、obj を消してからエラーを返す（discard）。
func (m *OverheadMeter) measureOnce(ctx context.Context, obj domain.Object, cleanup bool) (time.Duration, error) {
	made, err := m.settleAfter(ctx, obj, domain.OperationCreate, "")
	switch {
	case err != nil && made.sent:
		return 0, m.discard(ctx, obj, err)
	case err != nil || !cleanup:
		return made.took, err
	}
	deleted, err := m.settleAfter(ctx, obj, domain.OperationDelete, made.uid)
	if err != nil {
		if err = fmt.Errorf("clean up: %w", err); !deleted.sent {
			err = m.discard(ctx, obj, err)
		}
		return 0, err
	}
	return made.took, nil
}

// discard は、測るために作った obj を、測定に失敗した理由 cause のあとで消し、cause を返す。ctx が取り消されていても消し、
// 落ち着くのは待たない。もうなければそのままにする。消せなければ、残っていることを cause に足す。
func (m *OverheadMeter) discard(ctx context.Context, obj domain.Object, cause error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), overheadCleanupLimit)
	defer cancel()
	if _, err := m.submitter.Submit(ctx, obj, domain.OperationDelete); err != nil && !errors.Is(err, domain.ErrNotFound) {
		return fmt.Errorf("%w (and %s %s/%s, which the measurement created, may be left: %w)", cause, obj.GVK.Kind, obj.Namespace, obj.Name, err)
	}
	return cause
}

// settled は、settleAfter の結果。
type settled struct {
	// took は、送り始めてから、関係する最後の変更を受け取るまでの時間。
	took time.Duration
	// sent は、送信が成功したこと。落ち着くのを待てずにエラーになったときも true。
	sent bool
	// uid は、送ったオブジェクトの UID。
	uid string
}

// settleAfter は、obj に op を送ってから、obj に関係するオブジェクトの変更が Settle のあいだ来なくなるまで待つ。uid は削除の
// ときに分かっている obj の UID（作成なら送信の結果から取る）。関係する変更が1つも来なければ error を返す。
func (m *OverheadMeter) settleAfter(ctx context.Context, obj domain.Object, op domain.Operation, uid string) (settled, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	changes, err := m.watcher.WatchChanges(ctx, obj.Namespace)
	if err != nil {
		return settled{}, fmt.Errorf("watch %s: %w", obj.Namespace, err)
	}
	start := m.now()
	res, err := m.submitter.Submit(ctx, obj, op)
	if err != nil {
		return settled{}, err
	}
	out := settled{sent: true, uid: cmp.Or(res.UID, uid)}
	rel := newRelatedObjects(domain.ObjectRef{Namespace: obj.Namespace, Name: obj.Name})
	rel.addAll([]domain.ObjectRef{{Namespace: obj.Namespace, Name: obj.Name, UID: out.uid}})
	last, err := waitSettled(ctx, changes, rel, m.settle, m.limit)
	if err != nil {
		return out, fmt.Errorf("%s %s %s/%s: %w", op, obj.GVK.Kind, obj.Namespace, obj.Name, err)
	}
	out.took = last.Sub(start)
	return out, nil
}

// waitSettled は、rel に関係する変更が settle のあいだ来なくなるまで changes を読み、最後に関係する変更を
// 受け取った時刻を返す。関係するかがまだ分からない変更（所有者より先に届いた子など）は取っておき、関係する
// オブジェクトが増えるたびに見直す。
func waitSettled(ctx context.Context, changes <-chan domain.ObjectChange, rel *relatedObjects, settle, limit time.Duration) (time.Time, error) {
	var (
		last    time.Time
		pending []domain.ObjectChange
	)
	quiet := time.NewTimer(settle)
	defer quiet.Stop()
	deadline := time.NewTimer(limit)
	defer deadline.Stop()
	quiet.Stop() // 最初の関係する変更から測る。
	for {
		select {
		case c, ok := <-changes:
			if !ok {
				// changes は ctx が終わっても閉じるので、取り消されたのなら、それを理由にする。
				return time.Time{}, cmp.Or(ctx.Err(), errors.New("stopped watching before the changes settled"))
			}
			var found bool
			pending, last, found = takeRelated(rel, append(pending, c), last)
			if found {
				quiet.Reset(settle)
			}
		case <-quiet.C:
			return last, nil
		case <-deadline.C:
			if !last.IsZero() {
				return time.Time{}, fmt.Errorf("changes did not settle within %s", limit)
			}
			return time.Time{}, fmt.Errorf("no related change within %s", limit)
		case <-ctx.Done():
			return time.Time{}, ctx.Err()
		}
	}
}

// takeRelated は、changes のうち rel に関係するものを rel に足し（足したことで関係すると分かったものも、
// 増えなくなるまで繰り返して足す）、残りと、関係する変更の最も遅い時刻と、1つでも足したかを返す。
func takeRelated(rel *relatedObjects, changes []domain.ObjectChange, last time.Time) ([]domain.ObjectChange, time.Time, bool) {
	var found bool
	for added := true; added; {
		added = false
		rest := changes[:0:0]
		for _, c := range changes {
			if !rel.related(c.Object) {
				rest = append(rest, c)
				continue
			}
			rel.addAll([]domain.ObjectRef{c.Object})
			if c.At.After(last) {
				last = c.At
			}
			added, found = true, true
		}
		changes = rest
	}
	return changes, last, found
}
