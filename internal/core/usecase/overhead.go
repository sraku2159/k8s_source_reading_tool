package usecase

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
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
)

// OverheadRecording は、追跡ありの回を記録する口。*Tracing が満たす。
type OverheadRecording interface {
	Current() (domain.TraceID, bool)
	Start(ctx context.Context, header domain.TraceHeader) (domain.TraceID, error)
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
// それに関係するオブジェクト（docs/decisions/0016-trace-filtering.md と同じ決まり: 同じ名前か UID、持ち主の UID、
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

// Measure は、untraced を追跡せずに作成して落ち着くまでを測り、次に traced を作成する記録を始めて同じように測り、
// 2つの時間を domain.Overhead として traced のトレースに入れて記録を終え、そのトレースを返す。
//
// untraced と traced は、名前だけが違う同じデータにする。種類と namespace が違うか、名前が空か同じか、片方の名前が
// もう片方の名前に「-」を付けて始まる（関係するオブジェクトとみなされて、互いの変更が混ざる）なら
// domain.ErrInvalidArgument を返す。すでに記録の途中なら、何も送らずに domain.ErrAlreadyExists を返す。
// 作成した2つのオブジェクトは消さない。
func (m *OverheadMeter) Measure(ctx context.Context, untraced, traced domain.Object) (domain.Trace, error) {
	if err := checkOverheadPair(untraced, traced); err != nil {
		return domain.Trace{}, err
	}
	if id, ok := m.recording.Current(); ok {
		return domain.Trace{}, fmt.Errorf("measure overhead: trace %s is being recorded: %w", id, domain.ErrAlreadyExists)
	}
	without, err := m.settleAfter(ctx, untraced)
	if err != nil {
		return domain.Trace{}, fmt.Errorf("measure overhead without tracing: %w", err)
	}
	id, err := m.recording.Start(ctx, domain.TraceHeader{Object: domain.SubmittedObject{
		GVK: traced.GVK, Namespace: traced.Namespace, Name: traced.Name, Operation: domain.OperationCreate,
	}})
	if err != nil {
		return domain.Trace{}, fmt.Errorf("measure overhead: %w", err)
	}
	with, err := m.settleAfter(ctx, traced)
	if err == nil {
		err = m.recording.SetOverhead(id, domain.Overhead{WithTracing: with, WithoutTracing: without})
	} else {
		err = fmt.Errorf("measure overhead with tracing: %w", err)
	}
	trace, stopErr := m.recording.Stop(ctx)
	if err != nil {
		return trace, errors.Join(err, stopErr)
	}
	return trace, stopErr
}

// checkOverheadPair は、Measure の2つのオブジェクトが比べられる組かを確かめる。
func checkOverheadPair(untraced, traced domain.Object) error {
	switch {
	case untraced.Name == "" || traced.Name == "":
		return fmt.Errorf("measure overhead: names are required: %w", domain.ErrInvalidArgument)
	case untraced.GVK != traced.GVK || untraced.Namespace != traced.Namespace:
		return fmt.Errorf("measure overhead: %s %s/%s and %s %s/%s differ in kind or namespace: %w",
			untraced.GVK.Kind, untraced.Namespace, untraced.Name, traced.GVK.Kind, traced.Namespace, traced.Name, domain.ErrInvalidArgument)
	case untraced.Name == traced.Name ||
		strings.HasPrefix(untraced.Name, traced.Name+"-") || strings.HasPrefix(traced.Name, untraced.Name+"-"):
		return fmt.Errorf("measure overhead: names %q and %q would be taken as related: %w", untraced.Name, traced.Name, domain.ErrInvalidArgument)
	}
	return nil
}

// settleAfter は、obj を作成してから、obj に関係するオブジェクトの変更が Settle のあいだ来なくなるまで待ち、
// 作成を始めてから最後の変更を受け取るまでの時間を返す。関係する変更が1つも来なければ error を返す。
func (m *OverheadMeter) settleAfter(ctx context.Context, obj domain.Object) (time.Duration, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	changes, err := m.watcher.WatchChanges(ctx, obj.Namespace)
	if err != nil {
		return 0, fmt.Errorf("watch %s: %w", obj.Namespace, err)
	}
	start := m.now()
	res, err := m.submitter.Submit(ctx, obj, domain.OperationCreate)
	if err != nil {
		return 0, err
	}
	rel := newRelatedObjects(domain.SubmittedObject{GVK: obj.GVK, Namespace: obj.Namespace, Name: obj.Name})
	rel.addAll([]domain.ObjectRef{{Namespace: obj.Namespace, Name: obj.Name, UID: res.UID}})
	last, err := waitSettled(ctx, changes, rel, m.settle, m.limit)
	if err != nil {
		return 0, fmt.Errorf("%s %s/%s: %w", obj.GVK.Kind, obj.Namespace, obj.Name, err)
	}
	return last.Sub(start), nil
}

// waitSettled は、rel に関係する変更が settle のあいだ来なくなるまで changes を読み、最後に関係する変更を
// 受け取った時刻を返す。関係するかがまだ分からない変更（持ち主より先に届いた子など）は取っておき、関係する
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
				return time.Time{}, errors.New("stopped watching before the changes settled")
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
