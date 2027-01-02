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

// 関数の入口のスナップショットの空きの見積もりと、上限に足りるまで古いものから消す決まり
// （docs/decisions/0033-capture-space.md）。
//
// 記録を始める前に、次の記録で要るスナップショットの量を、詳しく記録する関数 f ごとに見積もる。どの値も、これまでの
// 記録の結果（残っているスナップショットの実際の大きさと、過去のトレースで入口に当たった回数）から出す。
//
//	上限   U = Σ M̂(c_f) × N_f × P(c_f)
//	期待値 E = Σ M̄(c_f) × E[K_f]
//
//	c_f    = 関数 f のコンポーネント
//	M̂(c)   = コンポーネント c で取った、残っているスナップショットのうち新しいもの CaptureSizeWindow 個の DiskUsage の最大
//	M̄(c)   = 同じスナップショットの DiskUsage の平均
//	         c のスナップショットが1つも残っていなければ、どのコンポーネントかを問わず新しいもの CaptureSizeWindow 個で
//	         出す（ほかのコンポーネントの実物で代える）。1つも残っていなければ分からない（その関数は U と E に入れない）
//	N_f    = 関数 f に指定した「スナップショットを取る回数」（domain.DetailedFunction.CaptureLimit）
//	P(c)   = 次の記録でアタッチする c のプロセスの数。回数はアタッチ（プロセス）ごとに数えるので掛ける。記録の途中に
//	         起動し直したプロセスには、もう取った分を引いた残りの回数だけを渡すので、数えなくてよい（Recording.capture）
//	K_f    = 1回の記録で f の入口に当たった回数（取ったマークと、当たったが取らなかったマークの和）。N_f × P(c_f) を超えた分は数えない
//	E[K_f] = 過去の記録での K_f の平均。次の記録のゴールに結んだトレースに f の記録があれば、それだけで数える
//
// U は「多くてもこれ以下」、E は「たぶんこのくらい」。U は大きさの最大と回数の上限を、E は大きさの平均と回数の平均を
// 掛ける。上限はコンポーネントのコンテナごとなので、空きもコンポーネントごとに「上限 − いま残しているスナップショットの
// 大きさの合計」（domain.CaptureDiskUsage。残したバイナリを、ビルドごとに1回数える）で出し、U が空きを超えるコンポーネントで警告する。そのまま始めるときは、U に足りるまで消す（E ではなく
// U に合わせる。足りずに新しい記録のスナップショットが取れないほうが、ゴールに結んでいない古いものが消えるより困るため）。
//
// プロセスのメモリの大きさは使わない。スナップショットは圧縮して置くので、圧縮する前のメモリの大きさを使うと、実物より
// 大きく出すぎる（docs/experiments/0024-detail-cost.md: 約 230MB のプロセスのスナップショットが約 29MB）。
//
// 外れやすい場面:
//   - 記録の途中にプロセスのメモリが増えると、M̂(c) を超えるスナップショットができる（U を超えることがある）。
//   - c のスナップショットが残っていない（初めてのコンポーネント、消したあと）と、ほかのコンポーネントの実物で代えるので、
//     大きさが違うことがある。残っている数が少ないと、M̂(c) と M̄(c) がぶれる。
//   - 過去の記録がない関数は E[K_f] が分からないので、E を出さない（U だけ）。
//   - トレースは詳しく記録した関数の一覧を持たないので、E[K_f] は f のマークがある記録だけで数える。当たらなかった
//     記録を数えない分、E は多めに出る。
//   - 残したバイナリは、U と E に入れない。前に取っていないビルドで記録すると、その分（1つ 40〜160MB）だけ多く使う。
//   - 過去の記録は、ゴールに結んだものと新しいもの CaptureHistoryLimit 本だけを読む。

// CaptureSizeWindow は、M̂(c) と M̄(c) を出すのに使う、新しいスナップショットの数。古いものほど、今のプロセスの
// 大きさから離れているため、新しいものだけを見る。
const CaptureSizeWindow = 20

// CaptureHistoryLimit は、E[K_f] を数えるのに読む過去のトレースの数（ゴールに結んだトレースのほか、新しいものから）。
// トレースはステップごと読むので、送信のページを開くたびに全部を読まない。
const CaptureHistoryLimit = 20

// CaptureSizeSource は、M̂(c) と M̄(c)（スナップショット1つの大きさ）をどのスナップショットから出したか。
type CaptureSizeSource string

const (
	// CaptureSizeUnknown は、スナップショットが1つも残っておらず、大きさが分からないこと。その関数は U と E に入れない。
	CaptureSizeUnknown CaptureSizeSource = ""
	// CaptureSizeFromComponent は、同じコンポーネントで取ったスナップショットから出したこと。
	CaptureSizeFromComponent CaptureSizeSource = "component"
	// CaptureSizeFromOthers は、同じコンポーネントのものがなく、ほかのコンポーネントのスナップショットで代えたこと。
	CaptureSizeFromOthers CaptureSizeSource = "other-components"
)

// CaptureFunctionEstimate は、詳しく記録する関数1つの見積もり（警告の関数ごとの行）。
type CaptureFunctionEstimate struct {
	Component domain.ComponentName
	Function  string
	// SizeMax は M̂(c_f)、SizeMean は M̄(c_f)（切り上げ）、SizeSamples は出すのに使ったスナップショットの数。
	// SizeSource が CaptureSizeUnknown ならどれも 0。
	SizeMax     int64
	SizeMean    int64
	SizeSamples int
	SizeSource  CaptureSizeSource
	// Limit は N_f、Processes は P(c_f)。
	Limit     int
	Processes int
	// Upper は M̂(c_f) × N_f × P(c_f)。大きさが分からなければ 0。
	Upper int64
	// Samples は、E[K_f] を数えた過去の記録の数。0 なら E[K_f] と Expected はない。
	Samples int
	// SameGoal は、E[K_f] を次の記録のゴールに結んだトレースだけで数えたこと。
	SameGoal bool
	// ExpectedHits は E[K_f]、Expected は M̄(c_f) × E[K_f]（バイト、切り上げ）。
	ExpectedHits float64
	Expected     int64
}

// HasExpected は、E を出せるかを返す（過去の記録があり、大きさが分かる）。
func (f CaptureFunctionEstimate) HasExpected() bool {
	return f.Samples > 0 && f.SizeSource != CaptureSizeUnknown
}

// CaptureComponentEstimate は、コンポーネント1つの空きと、そのまま始めたら消すスナップショット。
type CaptureComponentEstimate struct {
	Component domain.ComponentName
	// Budget はこのコンポーネントの上限、Used はいま残しているスナップショットの大きさの合計（domain.CaptureDiskUsage）、Free は Budget − Used。
	Budget int64
	Used   int64
	Free   int64
	// Upper は U、Expected は E（このコンポーネントの関数の和）。E は、E を出せた関数だけの和で、出せない関数（過去の
	// 記録がない、大きさが分からない）は入れない。HasExpected は、E を出せた関数が1つでもあること（false なら Expected を
	// 使わない）。どの関数を除いたかは、関数ごとの見積もり（CaptureFunctionEstimate.HasExpected）で分かる。
	Upper       int64
	Expected    int64
	HasExpected bool
	// UnknownSize は、大きさが分からず U に入れなかった関数があること。
	UnknownSize bool
	// Evict は、そのまま始めたら消すスナップショット（At の古いものから）。空きが U に足りていれば空。
	Evict []domain.Capture
	// Shortfall は、消せるものを全部消しても U に足りない分（バイト）。足りれば 0。
	Shortfall int64
}

// Short は、空きが U に足りないかを返す。
func (c CaptureComponentEstimate) Short() bool { return c.Upper > c.Free }

// CaptureSpaceEstimate は、次の記録で要るスナップショットの量の見積もり。並びはどれもコンポーネントと関数の名前の順。
type CaptureSpaceEstimate struct {
	Components []CaptureComponentEstimate
	Functions  []CaptureFunctionEstimate
	// Unreadable は、読めないゴールとトレース。1つでもあれば、どのスナップショットを残すかを確かめられないので、何も消さない。
	Unreadable []domain.Unreadable
}

// Short は、どれかのコンポーネントで空きが U に足りないかを返す（記録を始める画面で警告を出すかどうか）。
func (e CaptureSpaceEstimate) Short() bool {
	return slices.ContainsFunc(e.Components, CaptureComponentEstimate.Short)
}

// Evict は、そのまま始めたら消すスナップショットを、コンポーネントの順、その中は At の古いものから返す。
func (e CaptureSpaceEstimate) Evict() []domain.Capture {
	var out []domain.Capture
	for _, c := range e.Components {
		out = append(out, c.Evict...)
	}
	return out
}

// CaptureHits は、過去の記録1本で、詳しく記録する関数ごとに入口に当たった回数（K_f）。
type CaptureHits map[domain.DetailedFunctionKey]int

// CaptureSpaceInput は EstimateCaptureSpace の入力。
type CaptureSpaceInput struct {
	// Functions は、詳しく記録する関数。Processes にないコンポーネントの関数は、次の記録でアタッチしないので見積もらない。
	Functions []domain.DetailedFunction
	// Processes は、次の記録でアタッチするコンポーネントごとのプロセスの数（P(c)）。
	Processes map[domain.ComponentName]int
	// Stored は、いま残しているスナップショット（port.CaptureStore.List の順、At の古いものから）。
	Stored []domain.Capture
	// Protected は消さないスナップショット（ゴールに結んだトレースのもの、記録の途中のもの）。
	Protected map[domain.CaptureID]bool
	// Unreadable は、Protected を決めるのに読めなかったゴールとトレース。あれば Protected には Stored がすべて入る。
	Unreadable []domain.Unreadable
	// GoalHistory は次の記録のゴールに結んだ過去の記録、History はほかの過去の記録の K_f。
	GoalHistory []CaptureHits
	History     []CaptureHits
	// Budget は、コンポーネントのコンテナごとの上限（バイト）。
	Budget int64
}

// EstimateCaptureSpace は、次の記録で要るスナップショットの量を見積もり、空きが足りないコンポーネントでは、そのまま
// 始めたら消すスナップショットを選ぶ（純粋な関数。引数は書き換えない）。
func EstimateCaptureSpace(in CaptureSpaceInput) CaptureSpaceEstimate {
	sizes := captureSizes(in.Stored)
	var fns []CaptureFunctionEstimate
	for _, f := range in.Functions {
		if p := in.Processes[f.Component]; p > 0 {
			fns = append(fns, estimateFunction(f, p, sizes(f.Component), in.GoalHistory, in.History))
		}
	}
	slices.SortFunc(fns, func(a, b CaptureFunctionEstimate) int {
		return compareKeys(a.Component, a.Function, b.Component, b.Function)
	})
	used := captureUsage(in.Stored)
	var comps []CaptureComponentEstimate
	for _, f := range fns {
		if n := len(comps); n == 0 || comps[n-1].Component != f.Component {
			comps = append(comps, CaptureComponentEstimate{
				Component: f.Component, Budget: in.Budget, Used: used[f.Component],
				Free: in.Budget - used[f.Component],
			})
		}
		comps[len(comps)-1] = addFunction(comps[len(comps)-1], f)
	}
	for i, c := range comps {
		comps[i] = withEviction(c, in.Stored, in.Protected)
	}
	return CaptureSpaceEstimate{Components: comps, Functions: fns, Unreadable: in.Unreadable}
}

// captureSize は、M̂(c)、M̄(c)、使ったスナップショットの数と出どころ。
type captureSize struct {
	max, mean int64
	samples   int
	source    CaptureSizeSource
}

// captureSizes は、コンポーネントごとの大きさを出す関数を返す。stored は At の古いものから並ぶ。
func captureSizes(stored []domain.Capture) func(domain.ComponentName) captureSize {
	byComponent := map[domain.ComponentName][]int64{}
	var all []int64
	for _, c := range slices.Backward(stored) { // 新しいものから。
		if c.DiskUsage <= 0 {
			continue
		}
		if len(byComponent[c.Component]) < CaptureSizeWindow {
			byComponent[c.Component] = append(byComponent[c.Component], c.DiskUsage)
		}
		if len(all) < CaptureSizeWindow {
			all = append(all, c.DiskUsage)
		}
	}
	others := sizeOf(all, CaptureSizeFromOthers)
	return func(c domain.ComponentName) captureSize {
		if sizes := byComponent[c]; len(sizes) > 0 {
			return sizeOf(sizes, CaptureSizeFromComponent)
		}
		return others
	}
}

// sizeOf は、sizes の最大と平均（切り上げ）を返す。sizes が空なら分からない。
func sizeOf(sizes []int64, source CaptureSizeSource) captureSize {
	if len(sizes) == 0 {
		return captureSize{}
	}
	var sum int64
	for _, b := range sizes {
		sum += b
	}
	n := int64(len(sizes))
	return captureSize{max: slices.Max(sizes), mean: (sum + n - 1) / n, samples: len(sizes), source: source}
}

// estimateFunction は、関数1つの見積もりを作る。
func estimateFunction(f domain.DetailedFunction, processes int, size captureSize, goal, all []CaptureHits) CaptureFunctionEstimate {
	limit := f.CaptureLimit()
	e := CaptureFunctionEstimate{
		Component: f.Component, Function: f.Function,
		SizeMax: size.max, SizeMean: size.mean, SizeSamples: size.samples, SizeSource: size.source,
		Limit: limit, Processes: processes, Upper: size.max * int64(limit) * int64(processes),
	}
	maxHits := limit * processes
	key := f.Key()
	hits, sameGoal := hitsOf(goal, key, maxHits), true
	if len(hits) == 0 {
		hits, sameGoal = hitsOf(all, key, maxHits), false
	}
	if len(hits) == 0 {
		return e
	}
	sum := 0
	for _, h := range hits {
		sum += h
	}
	e.Samples, e.SameGoal = len(hits), sameGoal
	e.ExpectedHits = float64(sum) / float64(len(hits))
	// M̄ × sum / 回数 を切り上げる（整数で割り、小数を捨てて少なく見せない）。
	n := int64(len(hits))
	e.Expected = (size.mean*int64(sum) + n - 1) / n
	return e
}

// hitsOf は、history のうち key の関数の記録がある記録ごとに、当たった回数を limit で頭打ちにして返す。
func hitsOf(history []CaptureHits, key domain.DetailedFunctionKey, limit int) []int {
	var out []int
	for _, h := range history {
		if k, ok := h[key]; ok {
			out = append(out, min(k, limit))
		}
	}
	return out
}

// addFunction は、コンポーネントの見積もり c に関数 f の分を足した値を返す。U に入れられない関数（大きさが分からない）と
// E に入れられない関数（過去の記録がない）は、入れなかったことだけを残す。
func addFunction(c CaptureComponentEstimate, f CaptureFunctionEstimate) CaptureComponentEstimate {
	if f.SizeSource == CaptureSizeUnknown {
		c.UnknownSize = true
	} else {
		c.Upper += f.Upper
	}
	if f.HasExpected() {
		c.Expected += f.Expected
		c.HasExpected = true
	}
	return c
}

// withEviction は、空きが U に足りなければ、c のコンポーネントのスナップショットのうち Protected にないものを、At の
// 古いものから、空きが U に届くまで選んだ値を返す。全部選んでも足りなければ、足りない分を Shortfall に入れる。
func withEviction(c CaptureComponentEstimate, stored []domain.Capture, protected map[domain.CaptureID]bool) CaptureComponentEstimate {
	need := c.Upper - c.Free
	if need <= 0 {
		return c
	}
	space := newFreedSpace(stored, c.Component)
	for _, s := range evictionCandidates(stored, protected, c.Component) {
		if space.freed() >= need {
			break
		}
		c.Evict = append(c.Evict, s)
		space = space.without(s.ID)
	}
	c.Shortfall = max(need-space.freed(), 0)
	return c
}

// freedSpace は、コンポーネント1つのスナップショットを消していったときに戻る空き。残したバイナリの分は、同じビルドの
// 最後のスナップショットを消したときに戻る。
type freedSpace struct {
	before    int64
	remaining []domain.Capture
}

func newFreedSpace(stored []domain.Capture, component domain.ComponentName) freedSpace {
	own := evictionCandidates(stored, nil, component)
	return freedSpace{before: domain.CaptureDiskUsage(own), remaining: own}
}

// without は、スナップショット id を消したあとの値を返す。
func (f freedSpace) without(id domain.CaptureID) freedSpace {
	var rest []domain.Capture
	for _, c := range f.remaining {
		if c.ID != id {
			rest = append(rest, c)
		}
	}
	return freedSpace{before: f.before, remaining: rest}
}

// freed は、これまでに戻った空き（バイト）。
func (f freedSpace) freed() int64 { return f.before - domain.CaptureDiskUsage(f.remaining) }

func compareKeys(ac domain.ComponentName, af string, bc domain.ComponentName, bf string) int {
	return cmp.Or(cmp.Compare(ac, bc), cmp.Compare(af, bf))
}

// CaptureSpaceConfig は CaptureSpace の入力。
type CaptureSpaceConfig struct {
	// Captures は関数の入口のスナップショットの目録。要る。
	Captures port.CaptureStore
	// Traces は過去の記録（K_f と、ゴールに結んだスナップショット、記録の途中のトレース）を読むのに使う。要る。
	Traces port.TraceStore
	// Goals は、トレースを結んだゴール。要る。
	Goals *Goals
	// Detailed は、詳しく記録する関数の一覧。要る。
	Detailed DetailedFunctionLister
	// Budget は、コンポーネントのコンテナごとの上限（バイト）。0 なら DefaultCaptureBudget。負はエラー。
	// Recorder の CaptureBudget と同じ値にする。
	Budget int64
	// ReadBudget は、Budget を、見積もるたびに返す。nil なら、Budget の値を使い続ける。Recorder の ReadCaptureBudget と同じものにする。
	ReadBudget func() int64
	// Now は、消した記録の時刻にする今の時刻。nil なら time.Now。
	Now func() time.Time
}

// CaptureSpace は、次の記録で要るスナップショットの量を見積もり、そのまま始めるときに上限に足りるまで古いものから消す
// ユースケース。
type CaptureSpace struct {
	captures port.CaptureStore
	traces   port.TraceStore
	goals    *Goals
	detailed DetailedFunctionLister
	budget   func() int64
	now      func() time.Time
}

// NewCaptureSpace は CaptureSpace を返す。入力に欠けがあれば error を返す。
func NewCaptureSpace(cfg CaptureSpaceConfig) (*CaptureSpace, error) {
	switch {
	case cfg.Captures == nil:
		return nil, errors.New("capture space: missing Captures")
	case cfg.Traces == nil:
		return nil, errors.New("capture space: missing Traces")
	case cfg.Goals == nil:
		return nil, errors.New("capture space: missing Goals")
	case cfg.Detailed == nil:
		return nil, errors.New("capture space: missing Detailed")
	case cfg.Budget < 0:
		return nil, fmt.Errorf("capture space: Budget %d is negative: %w", cfg.Budget, domain.ErrInvalidArgument)
	}
	budget := cfg.Budget
	if budget == 0 {
		budget = DefaultCaptureBudget
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	return &CaptureSpace{
		captures: cfg.Captures, traces: cfg.Traces, goals: cfg.Goals, detailed: cfg.Detailed, budget: readBudget(cfg.ReadBudget, budget), now: now,
	}, nil
}

// CaptureSpaceRequest は、次の記録の内容。
type CaptureSpaceRequest struct {
	// Processes は、次の記録でアタッチするプロセス。
	Processes []domain.Process
	// Goal は次の記録を結ぶゴール。空ならゴールなし（E[K_f] を過去の記録全体で数える）。
	Goal domain.GoalID
}

// Estimate は、いまの目録と過去の記録から見積もる。何も消さない。読めない過去の記録は、当たった回数に数えない。知らないゴールには domain.ErrNotFound を返す。
func (s *CaptureSpace) Estimate(ctx context.Context, req CaptureSpaceRequest) (CaptureSpaceEstimate, error) {
	in, err := s.input(ctx, req)
	if err != nil {
		return CaptureSpaceEstimate{}, fmt.Errorf("estimate capture space: %w", err)
	}
	return EstimateCaptureSpace(in), nil
}

// EvictResult は Evict の結果。
type EvictResult struct {
	// Estimate は、消す前に作り直した見積もり。
	Estimate CaptureSpaceEstimate
	// Deleted は消したスナップショット。
	Deleted []domain.Capture
	// Failed は、消せなかったスナップショットと理由。残っているので、次の記録の始めにまた試す。
	Failed map[domain.CaptureID]error
	// Unrecorded は、消したが、マークを持つトレースに消した記録（domain.CaptureDeletion）を足せなかったスナップショットと
	// 理由。消したことは変わらない（トレースの画面では、上限のため消したとは出ず、開けないだけになる）。
	Unrecorded map[domain.CaptureID]error
}

// Evict は、見積もりを作り直し、空きが U に足りないコンポーネントで、ゴールに結んでいない、記録の途中でもない
// スナップショットを At の古いものから、空きが U に届くまで消す（そのまま始めるとき、記録を始める直前に呼ぶ）。
// 1つ消す前ごとに、消さないものかを読み直す（見積もりのあとでゴールに結んだトレースのスナップショットを消さないため）。
// 読めないゴールかトレースがあれば、何も消さない（protected）。1つが消せなくても Failed に入れ、次に古いものを消して続ける（そのため、見積もりの Evict と消すものが違うことがある）。
// 目録にない（ほかで消した）ものは、消えた分を空きに数えて飛ばす。消したものは、そのマークを持つトレースに、上限のため
// 消した記録を足す（recordDeletions）。見積もりを作れなかったときだけ error を返す。
func (s *CaptureSpace) Evict(ctx context.Context, req CaptureSpaceRequest) (EvictResult, error) {
	in, err := s.input(ctx, req)
	if err != nil {
		return EvictResult{}, fmt.Errorf("evict captures: %w", err)
	}
	res := EvictResult{Estimate: EstimateCaptureSpace(in)}
	for _, c := range res.Estimate.Components {
		need := c.Upper - c.Free
		space := newFreedSpace(in.Stored, c.Component)
		for _, cand := range evictionCandidates(in.Stored, in.Protected, c.Component) {
			if space.freed() >= need {
				break
			}
			err := s.deleteUnprotected(ctx, cand.ID)
			switch {
			case errors.Is(err, errCaptureProtected):
				continue
			case errors.Is(err, domain.ErrNotFound):
				space = space.without(cand.ID)
			case err != nil:
				if res.Failed == nil {
					res.Failed = map[domain.CaptureID]error{}
				}
				res.Failed[cand.ID] = err
			default:
				space = space.without(cand.ID)
				res.Deleted = append(res.Deleted, cand)
			}
		}
	}
	res.Unrecorded = s.recordDeletions(ctx, res.Deleted, domain.CaptureDeletedForSpace)
	return res, nil
}

// recordDeletions は、消したスナップショット deleted のマークを持つトレースに、reason で消した記録を足し、足せなかった
// スナップショットと理由を返す。トレースは、スナップショットの時刻を含む完了したトレース（captureOwnerCandidates）の
// マークから探す。マークを持つトレースが見つからない（トレースを消した、記録の外で取った）ものは、足す先がないので
// エラーにしない。読めないトレースがあるときは、それがマークを持っていたかもしれないので、見つからなかったものを理由と一緒に返す。
func (s *CaptureSpace) recordDeletions(ctx context.Context, deleted []domain.Capture, reason domain.CaptureDeletionReason) map[domain.CaptureID]error {
	if len(deleted) == 0 {
		return nil
	}
	fail := map[domain.CaptureID]error{}
	summaries, unreadable, err := domain.SplitUnreadable(s.traces.List(ctx, domain.TraceFilter{}))
	if err != nil {
		for _, c := range deleted {
			fail[c.ID] = err
		}
		return fail
	}
	at := s.now()
	found := map[domain.CaptureID]bool{}
	for id, captures := range captureOwnerCandidates(summaries, deleted) {
		t, err := s.traces.Get(ctx, id)
		if err != nil {
			if !errors.Is(err, domain.ErrNotFound) {
				for _, c := range captures {
					fail[c.ID] = fmt.Errorf("trace %s: %w", id, err)
				}
			}
			continue
		}
		for _, c := range markedCaptures(t, captures) {
			found[c.ID] = true
			d := domain.CaptureDeletion{Capture: c.ID, At: at, Reason: reason}
			if err := s.traces.AppendCaptureDeletion(ctx, id, d); err != nil {
				fail[c.ID] = fmt.Errorf("trace %s: %w", id, err)
			}
		}
	}
	for _, c := range deleted {
		if len(unreadable) > 0 && !found[c.ID] && fail[c.ID] == nil {
			fail[c.ID] = fmt.Errorf("the trace that took it may be unreadable: %w", domain.NewUnreadableError(unreadable))
		}
	}
	if len(fail) == 0 {
		return nil
	}
	return fail
}

// captureOwnerCandidates は、captures のスナップショットごとに、そのマークを持ちうるトレース（完了していて、
// 始めてから完了するまでにスナップショットの時刻 At を含むもの。完了した時刻が分からなければ、始めたあとのものを含む）を
// 選び、トレースごとにまとめて返す。マークは記録の途中に取ったスナップショットを指すので、時刻で絞ってからトレースを読む
// （トレースはステップごと読むため）。
func captureOwnerCandidates(summaries []domain.TraceSummary, captures []domain.Capture) map[domain.TraceID][]domain.Capture {
	out := map[domain.TraceID][]domain.Capture{}
	for _, c := range captures {
		for _, s := range summaries {
			if s.Finished && !c.At.Before(s.StartedAt) && (s.FinishedAt.IsZero() || !c.At.After(s.FinishedAt)) {
				out[s.ID] = append(out[s.ID], c)
			}
		}
	}
	return out
}

// markedCaptures は、captures のうち、トレース t のマーク（captureMarks）が指すものを、captures の順で返す。
func markedCaptures(t domain.Trace, captures []domain.Capture) []domain.Capture {
	marked := map[domain.CaptureID]bool{}
	for _, m := range captureMarks(t) {
		marked[m.Capture] = true
	}
	return keepCaptures(captures, marked)
}

// evictionCandidates は、stored のうち component のもので protected にないものを、stored の順（At の古いものから）で返す。
func evictionCandidates(stored []domain.Capture, protected map[domain.CaptureID]bool, component domain.ComponentName) []domain.Capture {
	var out []domain.Capture
	for _, s := range stored {
		if s.Component == component && !protected[s.ID] {
			out = append(out, s)
		}
	}
	return out
}

// errCaptureProtected は、見積もりのあとでゴールに結んだか記録が始まったスナップショットを消そうとしたこと。
var errCaptureProtected = fmt.Errorf("capture is linked to a goal or recording: %w", domain.ErrConflict)

func (s *CaptureSpace) deleteUnprotected(ctx context.Context, id domain.CaptureID) error {
	stored, _, err := domain.SplitUnreadable(s.captures.List(ctx)) // 目録を読めないものも、大きさと時刻は stored に入っている。
	if err != nil {
		return err
	}
	protected, _, err := s.protected(ctx, stored)
	if err != nil {
		return err
	}
	if protected[id] {
		return errCaptureProtected
	}
	return s.captures.Delete(ctx, id)
}

// input は、見積もりの入力を集める。
func (s *CaptureSpace) input(ctx context.Context, req CaptureSpaceRequest) (CaptureSpaceInput, error) {
	stored, _, err := domain.SplitUnreadable(s.captures.List(ctx)) // 目録を読めないものも、大きさと時刻は stored に入っている。
	if err != nil {
		return CaptureSpaceInput{}, err
	}
	protected, unreadable, err := s.protected(ctx, stored)
	if err != nil {
		return CaptureSpaceInput{}, err
	}
	goalHistory, history, err := s.history(ctx, req.Goal)
	if err != nil {
		return CaptureSpaceInput{}, err
	}
	processes := map[domain.ComponentName]int{}
	for _, p := range req.Processes {
		processes[p.Component]++
	}
	return CaptureSpaceInput{
		Functions: s.detailed.List(), Processes: processes,
		Stored: stored, Protected: protected, Unreadable: unreadable, GoalHistory: goalHistory, History: history, Budget: s.budget(),
	}, nil
}

// protected は、消さないスナップショットを返す。どれかのゴール（閉じたゴールを含む）に結んだトレースのマークが指す
// もの、記録の途中のトレース（マークはまだない）の始まりより後に取ったものを入れる。
//
// 読めないゴールかトレースがあれば、stored をすべて入れ、読めなかったものも返す。読めないゴールに結んだトレースも、読めない
// トレースのマークも分からず、残すはずのものを消しうるため。
func (s *CaptureSpace) protected(ctx context.Context, stored []domain.Capture) (map[domain.CaptureID]bool, []domain.Unreadable, error) {
	goals, unreadable, err := domain.SplitUnreadable(s.goals.List(ctx))
	if err != nil {
		return nil, nil, err
	}
	summaries, broken, err := domain.SplitUnreadable(s.traces.List(ctx, domain.TraceFilter{}))
	if err != nil {
		return nil, nil, err
	}
	unreadable = append(unreadable, broken...)
	out := map[domain.CaptureID]bool{}
	for _, g := range goals {
		for _, id := range g.Traces {
			t, broken, err := domain.SplitUnreadable(s.traces.Get(ctx, id))
			switch {
			case errors.Is(err, domain.ErrNotFound):
				continue
			case err != nil:
				return nil, nil, fmt.Errorf("trace %s: %w", id, err)
			}
			unreadable = append(unreadable, broken...)
			for _, m := range captureMarks(t) {
				out[m.Capture] = true
			}
		}
	}
	since, recording := recordingSince(summaries)
	for _, c := range stored {
		if len(unreadable) > 0 || recording && !c.At.Before(since) {
			out[c.ID] = true
		}
	}
	return out, uniqueUnreadable(unreadable), nil
}

// uniqueUnreadable は、同じもの（一覧でも、1つずつ読んだときにも読めなかったトレースなど）を1つにする。
func uniqueUnreadable(items []domain.Unreadable) []domain.Unreadable {
	var out []domain.Unreadable
	for _, u := range items {
		if !slices.ContainsFunc(out, func(o domain.Unreadable) bool { return o.Kind == u.Kind && o.ID == u.ID }) {
			out = append(out, u)
		}
	}
	return out
}

// recordingSince は、記録の途中のトレースのうち一番早く始めたものの StartedAt を返す。なければ false。
func recordingSince(summaries []domain.TraceSummary) (time.Time, bool) {
	var since time.Time
	found := false
	for _, s := range summaries {
		if !s.Finished && (!found || s.StartedAt.Before(since)) {
			since, found = s.StartedAt, true
		}
	}
	return since, found
}

// history は、K_f を数える過去の記録を、ゴール goal に結んだものと、それ以外の新しいもの CaptureHistoryLimit 本に
// 分けて返す。記録の途中のトレースと、見つからないトレースと、読めないトレースは飛ばす。
func (s *CaptureSpace) history(ctx context.Context, goal domain.GoalID) ([]CaptureHits, []CaptureHits, error) {
	inGoal := map[domain.TraceID]bool{}
	if goal != "" {
		g, err := s.goals.Get(ctx, goal)
		if err != nil {
			return nil, nil, fmt.Errorf("goal %s: %w", goal, err)
		}
		for _, id := range g.Traces {
			inGoal[id] = true
		}
	}
	summaries, _, err := domain.SplitUnreadable(s.traces.List(ctx, domain.TraceFilter{}))
	if err != nil {
		return nil, nil, err
	}
	var goalHits, hits []CaptureHits
	for _, sum := range summaries { // StartedAt の新しいものから。
		if !sum.Finished || !inGoal[sum.ID] && len(hits) >= CaptureHistoryLimit {
			continue
		}
		t, broken, err := domain.SplitUnreadable(s.traces.Get(ctx, sum.ID))
		switch {
		case errors.Is(err, domain.ErrNotFound), len(broken) > 0:
			continue
		case err != nil:
			return nil, nil, fmt.Errorf("trace %s: %w", sum.ID, err)
		}
		if inGoal[sum.ID] {
			goalHits = append(goalHits, traceHits(t))
		} else {
			hits = append(hits, traceHits(t))
		}
	}
	return goalHits, hits, nil
}

// traceHits は、トレース t で、関数ごとに入口に当たった回数（取ったマークと、入口に当たったが取らなかったマークの和）を
// 返す。アタッチできなかった関数（goroutine のない取らなかったマークだけ）は入れない（当たったかどうか分からないため）。
func traceHits(t domain.Trace) CaptureHits {
	out := CaptureHits{}
	if t.Result == nil {
		return out
	}
	for _, m := range t.Result.Captures {
		out[domain.DetailedFunctionKey{Component: m.Component, Function: m.Function}]++
	}
	for _, m := range t.Result.CaptureSkips {
		if m.Goroutine != 0 { // goroutine のないマークは、アタッチできなかったこと（入口に当たったのではない）。
			out[domain.DetailedFunctionKey{Component: m.Component, Function: m.Function}]++
		}
	}
	return out
}
