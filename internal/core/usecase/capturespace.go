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
// 記録を始める前に、次の記録で要るスナップショットの量を、詳しく記録する関数 f ごとに見積もる。
//
//	上限   U = Σ M(c_f) × N_f × P(c_f)
//	期待値 E = Σ M(c_f) × E[K_f]
//
//	c_f    = 関数 f のコンポーネント
//	M(c)   = コンポーネント c のスナップショット1つの大きさ。記録を始める直前に読んだ c のプロセスのメモリの大きさ。
//	         読めなければ、c で直前に取ったスナップショットの DiskUsage。どちらもなければ分からない（その関数は U に入れない）
//	N_f    = 関数 f に指定した「スナップショットを取る回数」（domain.DetailedFunction.CaptureLimit）
//	P(c)   = 次の記録で取り付ける c のプロセスの数。回数は取り付け（プロセス）ごとに数えるので掛ける
//	K_f    = 1回の記録で f の入口に当たった回数（取ったマークと、当たったが取らなかったマークの和）。N_f × P(c_f) を超えた分は数えない
//	E[K_f] = 過去の記録での K_f の平均。次の記録のゴールに結んだトレースに f の記録があれば、それだけで数える
//
// U は「多くてもこれ以下」、E は「たぶんこのくらい」。上限はコンポーネントのコンテナごとなので、空きもコンポーネントごとに
// 「上限 − いま残しているスナップショットの DiskUsage の合計」で出し、U が空きを超えるコンポーネントで警告する。
// そのまま始めるときは、U に足りるまで消す（E ではなく U に合わせる。足りずに新しい記録のスナップショットが取れないほうが、
// ゴールに結んでいない古いものが消えるより困るため）。
//
// 外れやすい場面:
//   - 記録の途中にプロセスのメモリが増えると、M(c) を超えるスナップショットができる（U を超えることがある）。
//   - 過去の記録がない関数は E[K_f] が分からないので、E を出さない（U だけ）。
//   - トレースは詳しく記録した関数の一覧を持たないので、E[K_f] は f のマークがある記録だけで数える。当たらなかった
//     記録を数えない分、E は多めに出る。
//   - 過去の記録は、ゴールに結んだものと新しいもの CaptureHistoryLimit 本だけを読む。

// CaptureHistoryLimit は、E[K_f] を数えるのに読む過去のトレースの数（ゴールに結んだトレースのほか、新しいものから）。
// トレースはステップごと読むので、送信のページを開くたびに全部を読まない。
const CaptureHistoryLimit = 20

// CaptureSizeSource は、M(c)（スナップショット1つの大きさ）をどこから取ったか。
type CaptureSizeSource string

const (
	// CaptureSizeUnknown は、M(c) が分からないこと。その関数は U と E に入れない。
	CaptureSizeUnknown CaptureSizeSource = ""
	// CaptureSizeFromMemory は、記録を始める直前に読んだプロセスのメモリの大きさ。
	CaptureSizeFromMemory CaptureSizeSource = "process-memory"
	// CaptureSizeFromLastCapture は、そのコンポーネントで直前に取ったスナップショットの DiskUsage。
	CaptureSizeFromLastCapture CaptureSizeSource = "last-capture"
)

// CaptureFunctionEstimate は、詳しく記録する関数1つの見積もり（警告の関数ごとの行）。
type CaptureFunctionEstimate struct {
	Component domain.ComponentName
	Function  string
	// Size は M(c_f)。SizeSource が CaptureSizeUnknown なら 0。
	Size       int64
	SizeSource CaptureSizeSource
	// Limit は N_f、Processes は P(c_f)。
	Limit     int
	Processes int
	// Upper は M(c_f) × N_f × P(c_f)。Size が分からなければ 0。
	Upper int64
	// Samples は、E[K_f] を数えた過去の記録の数。0 なら E[K_f] と Expected はない。
	Samples int
	// SameGoal は、E[K_f] を次の記録のゴールに結んだトレースだけで数えたこと。
	SameGoal bool
	// ExpectedHits は E[K_f]、Expected は M(c_f) × E[K_f]（バイト、切り上げ）。
	ExpectedHits float64
	Expected     int64
}

// HasExpected は、E[K_f] を出せるかを返す（過去の記録があり、M(c_f) が分かる）。
func (f CaptureFunctionEstimate) HasExpected() bool {
	return f.Samples > 0 && f.SizeSource != CaptureSizeUnknown
}

// CaptureComponentEstimate は、コンポーネント1つの空きと、そのまま始めたら消すスナップショット。
type CaptureComponentEstimate struct {
	Component domain.ComponentName
	// Budget はこのコンポーネントの上限、Used はいま残しているスナップショットの DiskUsage の合計、Free は Budget − Used。
	Budget int64
	Used   int64
	Free   int64
	// Upper は U、Expected は E（このコンポーネントの関数の和）。Expected は、どれかの関数で E[K_f] が出せないとき、
	// 出せた関数だけの和（HasExpected が false なら使わない）。
	Upper       int64
	Expected    int64
	HasExpected bool
	// UnknownSize は、M(c) が分からず U に入れなかった関数があること。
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
	// Functions は、詳しく記録する関数。Processes にないコンポーネントの関数は、次の記録で取り付けないので見積もらない。
	Functions []domain.DetailedFunction
	// Processes は、次の記録で取り付けるコンポーネントごとのプロセスの数（P(c)）。
	Processes map[domain.ComponentName]int
	// Memory は、記録を始める直前に読めたコンポーネントのプロセスのメモリの大きさ（同じコンポーネントのプロセスが
	// 複数あれば大きいほう）。読めなかったコンポーネントは入れない。
	Memory map[domain.ComponentName]int64
	// Stored は、いま残しているスナップショット（port.CaptureStore.List の順、At の古いものから）。
	Stored []domain.Capture
	// Protected は消さないスナップショット（ゴールに結んだトレースのもの、記録の途中のもの）。
	Protected map[domain.CaptureID]bool
	// GoalHistory は次の記録のゴールに結んだ過去の記録、History はほかの過去の記録の K_f。
	GoalHistory []CaptureHits
	History     []CaptureHits
	// Budget は、コンポーネントのコンテナごとの上限（バイト）。
	Budget int64
}

// EstimateCaptureSpace は、次の記録で要るスナップショットの量を見積もり、空きが足りないコンポーネントでは、そのまま
// 始めたら消すスナップショットを選ぶ（純粋な関数。引数は書き換えない）。
func EstimateCaptureSpace(in CaptureSpaceInput) CaptureSpaceEstimate {
	sizes := captureSizes(in.Memory, in.Stored)
	var fns []CaptureFunctionEstimate
	for _, f := range in.Functions {
		if p := in.Processes[f.Component]; p > 0 {
			fns = append(fns, estimateFunction(f, p, sizes[f.Component], in.GoalHistory, in.History))
		}
	}
	slices.SortFunc(fns, func(a, b CaptureFunctionEstimate) int {
		return compareKeys(a.Component, a.Function, b.Component, b.Function)
	})
	used := map[domain.ComponentName]int64{}
	for _, c := range in.Stored {
		used[c.Component] += c.DiskUsage
	}
	var comps []CaptureComponentEstimate
	for _, f := range fns {
		if n := len(comps); n == 0 || comps[n-1].Component != f.Component {
			comps = append(comps, CaptureComponentEstimate{
				Component: f.Component, Budget: in.Budget, Used: used[f.Component],
				Free: in.Budget - used[f.Component], HasExpected: true,
			})
		}
		comps[len(comps)-1] = addFunction(comps[len(comps)-1], f)
	}
	for i, c := range comps {
		comps[i] = withEviction(c, in.Stored, in.Protected)
	}
	return CaptureSpaceEstimate{Components: comps, Functions: fns}
}

// captureSize は、M(c) とその出どころ。
type captureSize struct {
	bytes  int64
	source CaptureSizeSource
}

// captureSizes は、コンポーネントごとの M(c) を返す。メモリの大きさを先に使い、なければ直前のスナップショットの DiskUsage。
func captureSizes(memory map[domain.ComponentName]int64, stored []domain.Capture) map[domain.ComponentName]captureSize {
	out := map[domain.ComponentName]captureSize{}
	for _, c := range stored { // At の古いものから並ぶので、最後に入れたものが直前のスナップショット。
		if c.DiskUsage > 0 {
			out[c.Component] = captureSize{bytes: c.DiskUsage, source: CaptureSizeFromLastCapture}
		}
	}
	for c, m := range memory {
		if m > 0 {
			out[c] = captureSize{bytes: m, source: CaptureSizeFromMemory}
		}
	}
	return out
}

// estimateFunction は、関数1つの見積もりを作る。
func estimateFunction(f domain.DetailedFunction, processes int, size captureSize, goal, all []CaptureHits) CaptureFunctionEstimate {
	limit := f.CaptureLimit()
	e := CaptureFunctionEstimate{
		Component: f.Component, Function: f.Function, Size: size.bytes, SizeSource: size.source,
		Limit: limit, Processes: processes, Upper: size.bytes * int64(limit) * int64(processes),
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
	// M × sum / 回数 を切り上げる（整数で割り、小数を捨てて少なく見せない）。
	n := int64(len(hits))
	e.Expected = (size.bytes*int64(sum) + n - 1) / n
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

// addFunction は、コンポーネントの見積もり c に関数 f の分を足した値を返す。
func addFunction(c CaptureComponentEstimate, f CaptureFunctionEstimate) CaptureComponentEstimate {
	if f.SizeSource == CaptureSizeUnknown {
		c.UnknownSize = true
		c.HasExpected = false
		return c
	}
	c.Upper += f.Upper
	if !f.HasExpected() {
		c.HasExpected = false
		return c
	}
	c.Expected += f.Expected
	return c
}

// withEviction は、空きが U に足りなければ、c のコンポーネントのスナップショットのうち Protected にないものを、At の
// 古いものから、空きが U に届くまで選んだ値を返す。全部選んでも足りなければ、足りない分を Shortfall に入れる。
func withEviction(c CaptureComponentEstimate, stored []domain.Capture, protected map[domain.CaptureID]bool) CaptureComponentEstimate {
	need := c.Upper - c.Free
	if need <= 0 {
		return c
	}
	var freed int64
	for _, s := range evictionCandidates(stored, protected, c.Component) {
		if freed >= need {
			break
		}
		c.Evict = append(c.Evict, s)
		freed += s.DiskUsage
	}
	c.Shortfall = max(need-freed, 0)
	return c
}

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
	// Memory は、プロセスのメモリの大きさ（バイト）を読む。nil なら読まない（M(c) は直前のスナップショットの大きさ）。
	// 読めなかったプロセスは誤りを返す（そのコンポーネントは直前のスナップショットの大きさを使う）。
	Memory func(ctx context.Context, p domain.Process) (int64, error)
	// Budget は、コンポーネントのコンテナごとの上限（バイト）。0 なら DefaultCaptureBudget。負は誤り。
	// Recorder の CaptureBudget と同じ値にする。
	Budget int64
}

// CaptureSpace は、次の記録で要るスナップショットの量を見積もり、そのまま始めるときに上限に足りるまで古いものから消す
// ユースケース。
type CaptureSpace struct {
	captures port.CaptureStore
	traces   port.TraceStore
	goals    *Goals
	detailed DetailedFunctionLister
	memory   func(ctx context.Context, p domain.Process) (int64, error)
	budget   int64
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
	return &CaptureSpace{
		captures: cfg.Captures, traces: cfg.Traces, goals: cfg.Goals, detailed: cfg.Detailed, memory: cfg.Memory, budget: budget,
	}, nil
}

// CaptureSpaceRequest は、次の記録の内容。
type CaptureSpaceRequest struct {
	// Processes は、次の記録で取り付けるプロセス。
	Processes []domain.Process
	// Goal は次の記録を結ぶゴール。空ならゴールなし（E[K_f] を過去の記録全体で数える）。
	Goal domain.GoalID
}

// Estimate は、いまの目録と過去の記録から見積もる。何も消さない。知らないゴールには domain.ErrNotFound を返す。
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
}

// Evict は、見積もりを作り直し、空きが U に足りないコンポーネントで、ゴールに結んでいない、記録の途中でもない
// スナップショットを At の古いものから、空きが U に届くまで消す（そのまま始めるとき、記録を始める直前に呼ぶ）。
// 1つ消す前ごとに、消さないものかを読み直す（見積もりのあとでゴールに結んだトレースのスナップショットを消さないため）。
// 1つが消せなくても Failed に入れ、次に古いものを消して続ける（そのため、見積もりの Evict と消すものが違うことがある）。
// 目録にない（ほかで消した）ものは、消えた分を空きに数えて飛ばす。見積もりを作れなかったときだけ error を返す。
func (s *CaptureSpace) Evict(ctx context.Context, req CaptureSpaceRequest) (EvictResult, error) {
	in, err := s.input(ctx, req)
	if err != nil {
		return EvictResult{}, fmt.Errorf("evict captures: %w", err)
	}
	res := EvictResult{Estimate: EstimateCaptureSpace(in)}
	for _, c := range res.Estimate.Components {
		need := c.Upper - c.Free
		var freed int64
		for _, cand := range evictionCandidates(in.Stored, in.Protected, c.Component) {
			if freed >= need {
				break
			}
			err := s.deleteUnprotected(ctx, cand.ID)
			switch {
			case errors.Is(err, errCaptureProtected):
				continue
			case errors.Is(err, domain.ErrNotFound):
				freed += cand.DiskUsage
			case err != nil:
				if res.Failed == nil {
					res.Failed = map[domain.CaptureID]error{}
				}
				res.Failed[cand.ID] = err
			default:
				freed += cand.DiskUsage
				res.Deleted = append(res.Deleted, cand)
			}
		}
	}
	return res, nil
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
	stored, err := s.captures.List(ctx)
	if err != nil {
		return err
	}
	protected, err := s.protected(ctx, stored)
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
	stored, err := s.captures.List(ctx)
	if err != nil {
		return CaptureSpaceInput{}, err
	}
	protected, err := s.protected(ctx, stored)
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
		Functions: s.detailed.List(), Processes: processes, Memory: s.readMemory(ctx, req.Processes),
		Stored: stored, Protected: protected, GoalHistory: goalHistory, History: history, Budget: s.budget,
	}, nil
}

// readMemory は、プロセスのメモリの大きさを読み、コンポーネントごとに大きいほうを返す。読めなかったプロセスは入れない。
func (s *CaptureSpace) readMemory(ctx context.Context, processes []domain.Process) map[domain.ComponentName]int64 {
	out := map[domain.ComponentName]int64{}
	if s.memory == nil {
		return out
	}
	for _, p := range processes {
		if m, err := s.memory(ctx, p); err == nil && m > out[p.Component] {
			out[p.Component] = m
		}
	}
	return out
}

// protected は、消さないスナップショットを返す。どれかのゴール（閉じたゴールを含む）に結んだトレースのマークが指す
// もの、記録の途中のトレース（マークはまだない）の始まりより後に取ったものを入れる。
func (s *CaptureSpace) protected(ctx context.Context, stored []domain.Capture) (map[domain.CaptureID]bool, error) {
	goals, err := s.goals.List(ctx)
	if err != nil {
		return nil, err
	}
	out := map[domain.CaptureID]bool{}
	for _, g := range goals {
		for _, id := range g.Traces {
			t, err := s.traces.Get(ctx, id)
			switch {
			case errors.Is(err, domain.ErrNotFound):
				continue
			case err != nil:
				return nil, fmt.Errorf("trace %s: %w", id, err)
			}
			for _, m := range captureMarks(t) {
				out[m.Capture] = true
			}
		}
	}
	summaries, err := s.traces.List(ctx, domain.TraceFilter{})
	if err != nil {
		return nil, err
	}
	if since, ok := recordingSince(summaries); ok {
		for _, c := range stored {
			if !c.At.Before(since) {
				out[c.ID] = true
			}
		}
	}
	return out, nil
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
// 分けて返す。記録の途中のトレースと、見つからないトレースは飛ばす。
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
	summaries, err := s.traces.List(ctx, domain.TraceFilter{})
	if err != nil {
		return nil, nil, err
	}
	var goalHits, hits []CaptureHits
	for _, sum := range summaries { // StartedAt の新しいものから。
		if !sum.Finished || !inGoal[sum.ID] && len(hits) >= CaptureHistoryLimit {
			continue
		}
		t, err := s.traces.Get(ctx, sum.ID)
		switch {
		case errors.Is(err, domain.ErrNotFound):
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
// 返す。取り付けられなかった関数（goroutine のない取らなかったマークだけ）は入れない（当たったかどうか分からないため）。
func traceHits(t domain.Trace) CaptureHits {
	out := CaptureHits{}
	if t.Result == nil {
		return out
	}
	for _, m := range t.Result.Captures {
		out[domain.DetailedFunctionKey{Component: m.Component, Function: m.Function}]++
	}
	for _, m := range t.Result.CaptureSkips {
		if m.Goroutine != 0 { // goroutine のないマークは、取り付けられなかったこと（入口に当たったのではない）。
			out[domain.DetailedFunctionKey{Component: m.Component, Function: m.Function}]++
		}
	}
	return out
}
