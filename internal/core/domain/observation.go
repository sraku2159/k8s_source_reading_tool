package domain

import (
	"fmt"
	"maps"
	"time"
)

// GoroutineID は goroutine の ID。
type GoroutineID int64

// Frame はスタックのフレーム。値は FrameValues に分けて持つ。
type Frame struct {
	Function string
	// File はリポジトリからの相対パス。デバッグ情報の絶対パスは、追跡の実装が相対パスに直す。
	File string
	Line int
}

// ValueRef は、あとから中身を開く値への参照。ポインタの先などを Debugger.LoadValue で開く。
type ValueRef string

// Value は引数やローカル変数の値。
type Value struct {
	Name string
	// Type は宣言された型。
	Type string
	// ConcreteType は interface の値に入っている具象型（例: *apps.Deployment）。interface でなければ空。
	ConcreteType string
	// Text は値を1行で表した文字列。
	Text     string
	Children []Value
	// Ref は、まだ開いていない中身があるときの参照。開ききっていれば空。
	Ref ValueRef
	// Unreadable は、値を読めなかったときの理由（例: デバッグ情報に場所がない、メモリを読めなかった）。読めたときは空。
	// 空でなければ、Text、Children、Ref は空にする。名前と型は分かる範囲で埋める
	// （docs/decisions/0007-ebpf-main-tracing.md の「中心のパッケージへの影響」）。
	Unreadable string
	// Space は、この値そのものが置かれているメモリの空間。分からなければ SpaceUnknown（古い記録もこれになる）。
	Space Space
	// Address は、この値そのもののアドレス。レジスタにあるとき（SpaceRegister）と分からないときは 0。
	// アドレスが分かっても空間を決められないときは、Space を SpaceUnknown にして Address だけ埋めてよい。
	Address uint64
	// PointsTo は、ポインタ、スライス、文字列、マップ、チャネル、関数、インターフェースの値が指す先の空間。
	// 指す値でないとき、nil のとき、分からないときは SpaceUnknown。
	PointsTo Space
	// Doubt は、代入する前の値（スタックに残っていた、意味のない値）かもしれないときの理由。確かな値では空。
	// 値は隠さずに、理由と一緒に出す。
	Doubt ValueDoubt
}

// ValueDoubt は、代入する前の値かもしれない理由。
type ValueDoubt string

const (
	// DoubtNoSource は、デバッグ情報だけでは代入が済んでいるかを決められず（Go 1.9 以前など）、ソースも読めないこと。
	DoubtNoSource ValueDoubt = "no-source"
	// DoubtSameName は、同じ名前の変数が関数の中に2つ以上あり、どの変数の値か決められないこと。
	DoubtSameName ValueDoubt = "same-name"
)

// FrameValues は1つのフレームの引数とローカル変数。
type FrameValues struct {
	Args   []Value
	Locals []Value
	// Point は、この値を関数のどこで観測したか。まだ値のない変数は入れないので、入口では引数だけになり、行と戻りでは、そこ
	// までに宣言したローカル変数だけになる。分からなければ空（ブレークポイント、スナップショット、古い記録）。
	Point ProbePoint
}

// DetailLevel は記録の詳しさ。
type DetailLevel string

const (
	// DetailStep は、観測した関数のフレームの値と、スタックの関数名と位置だけを記録する。
	DetailStep DetailLevel = "step"
	// DetailFull は、スタックのすべてのフレームの引数とローカル変数を記録する。
	DetailFull DetailLevel = "full"
)

// ProbeID は観測する箇所の ID。
type ProbeID string

// Probe は観測する箇所の定義。定義はデータとして持ち、足すときは定義だけを足す。
// 関数の入口、関数の中の行、関数の戻りのどれか1つを観測する（Point）。File、Line、Return がどれも空なら入口。
type Probe struct {
	ID        ProbeID
	Component ComponentName
	// Function は関数のシンボル（例: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment）。
	// 行や戻りを観測するときも、その行や戻りを含む関数のシンボルにする。イベントの Function とスタックの先頭に使う。
	Function string
	// File と Line は、関数の中の行を観測するときの位置。File はリポジトリからの相対パス（Frame.File と同じ決まり）、
	// Line は1から数える。2つはそろえて指定する。
	File string
	Line int
	// Return が true なら、関数の戻りを観測する。行と同時には指定しない。同じ関数の入口と戻りを観測するときは、
	// 別の ID の Probe にする（関連付けのルールは観測する箇所の組ごとに前後を決める）。
	Return bool
	Detail DetailLevel
	// Condition は、観測する条件の式。空なら常に観測する。式は観測する位置で評価する（Extract と同じ）。
	// Condition と Extract の式は、観測の式の文法（docs/decisions/0008-probe-expressions.md の「文法」）で書く。
	// 文法は Delve の式の小さな部分集合で、変数、フィールド、定数と変数の添字、len()、string()、.(型)、
	// runtime.curg、比較、整数の + と -、&& と || だけを書ける。map の添字、関数とメソッドの呼び出し、スライスの
	// 切り出し、& と * は書けない。構文は ValidateExprs で確かめる。この文法の式は、Delve でも同じ意味になる。
	Condition string
	// Extract は、取り出す値の式。関連付けと絞り込みに使い、ステップにも残して画面に出す（Step.Extracted）。
	// 入口では引数、行ではその行で見える引数とローカル変数、戻りでは引数と名前のある戻り値を読める。名前のない戻り値（Delve の表示の ~r0）は書けない。
	// 結果は文字列、整数、真偽値のどれかになる式にする（構造体、スライス、ポインタそのものは取り出さない）。
	Extract []Extraction
	// StepKind はトレースに出すステップの種類（例: apiserver-create、etcd-write）。
	StepKind string
	// Description は、このステップで何が起きるかの説明（2〜3文、例: どのリソースを、どの関数が、何に書くか）。
	// トレースからサブゴールを下書きするとき、このステップから始まるサブゴールの説明に使う。空でもよい。
	Description string
	// CarryTo が空でなければ、観測したイベントをステップにせず、取り出した値を、同じプロセスの同じ goroutine で次に観測した
	// CarryTo の定義のイベントに渡す（Event.Carried）。間にほかの定義のイベントがあっても渡す。値が必要な位置（例: etcd への
	// 書き込みの戻り）と、値を読める位置（例: 要求したユーザーを引数に持つ関数）が違うときに使う。組み込みの定義だけが使い、
	// StepKind は一覧に出す名前としてだけ使う。追跡の方式はこの項目を見ない（記録のユースケースが見る）。
	CarryTo ProbeID
}

// ProbePoint は、観測する箇所が関数のどこを観測するか。
type ProbePoint string

const (
	// ProbeEntry は関数の入口。
	ProbeEntry ProbePoint = "entry"
	// ProbeLine は関数の中の行。その行を実行する直前に観測する。
	ProbeLine ProbePoint = "line"
	// ProbeReturn は関数の戻り。
	ProbeReturn ProbePoint = "return"
)

// Point は、観測する箇所が関数のどこを観測するかを返す。ValidatePoint を通らない定義では意味を持たない。
func (p Probe) Point() ProbePoint {
	switch {
	case p.File != "" || p.Line != 0:
		return ProbeLine
	case p.Return:
		return ProbeReturn
	default:
		return ProbeEntry
	}
}

// ValidatePoint は、観測する位置の決まりを確かめる。File と Line がそろっていないとき、File が
// CleanRepoPath を通らないか整えた形でないとき、Line が1より小さいとき、行と戻りを同時に指すときに、
// ErrInvalidArgument を包んだエラーを返す。
func (p Probe) ValidatePoint() error {
	if p.File == "" && p.Line == 0 {
		return nil
	}
	if p.File == "" || p.Line < 1 {
		return fmt.Errorf("probe %q: file %q and line %d must be set together, with line from 1: %w", p.ID, p.File, p.Line, ErrInvalidArgument)
	}
	if c, err := CleanRepoPath(p.File); err != nil || c != p.File {
		return fmt.Errorf("probe %q: file %q must be a clean path relative to the repository: %w", p.ID, p.File, ErrInvalidArgument)
	}
	if p.Return {
		return fmt.Errorf("probe %q: a probe observes either a line or the return, not both: %w", p.ID, ErrInvalidArgument)
	}
	return nil
}

// Extraction は、取り出す値の名前と式。
type Extraction struct {
	Name string
	Expr string
}

// Location はブレークポイントの位置。File と Line か、Function のどちらかを指定する。
type Location struct {
	File     string
	Line     int
	Function string
}

// Event は、追跡の方式が観測した出来事。
type Event struct {
	Probe     ProbeID
	Component ComponentName
	Function  string
	Goroutine GoroutineID
	Time      time.Time
	// Stack は呼び出された側から順に並べたスタック（先頭が観測した関数のフレーム）。
	Stack []Frame
	// Values は Stack の先頭から順にフレームの値を並べたもの。Stack より短くてよい。
	Values []FrameValues
	// Extracted は Probe.Extract で取り出した値（名前から値）。追跡の方式によらず、文字列は引用符を付けずにそのまま
	// （string() の結果も同じ）、整数は10進、真偽値は true か false にする。読めない値は空にする
	// （docs/decisions/0008-probe-expressions.md の「取り出した値の文字列」）。
	Extracted map[string]string
}

// Carried は、Probe.CarryTo の定義が取り出した値 values を Extracted に足したイベントを返す。e が自分で取り出した値は
// 置き換えない。e と values は書き換えない。
func (e Event) Carried(values map[string]string) Event {
	if len(values) == 0 {
		return e
	}
	merged := maps.Clone(values)
	maps.Copy(merged, e.Extracted)
	e.Extracted = merged
	return e
}

// LostEvents は、観測したのに届かなかったイベントの数の通知。追跡（TracerEvent）と接続の観測（NetEvent）のどちらも、抜けた位置に
// これを流す。流すのは、観測した側が読み手の遅れで溜めきれずに捨てたときと、通信が切れたかデタッチに失敗して、すべて届いたかを
// 確かめられなかったとき（LostUncounted）。Count は、分かっている数で、1以上。実際はそれより多いことがある。
type LostEvents struct {
	Component ComponentName
	Time      time.Time
	Count     int
}

// LostUncounted は、すべて届いたかを確かめられず、数の分からない通知を返す。Count は、いちばん小さい 1 にする。
func LostUncounted(component ComponentName, at time.Time) LostEvents {
	return LostEvents{Component: component, Time: at, Count: 1}
}

// Validate は、Count が1以上であることを確かめる。満たさないときは ErrInvalidArgument を包んで返す。
func (l LostEvents) Validate() error {
	if l.Count < 1 {
		return fmt.Errorf("lost count %d: %w", l.Count, ErrInvalidArgument)
	}
	return nil
}

// TracerEvent は、追跡（port.TraceSession）が流すもの（docs/decisions/0032-lost-events-sum-type.md）。観測した
// イベント（Event）と捨てた数の通知（Lost）のどちらか1つだけを持つ和型。接続の観測の NetEvent と同じ形にする。
// 作るときは TracedEvent か TracerLost を使う。
type TracerEvent struct {
	Event *Event
	Lost  *LostEvents
}

// TracedEvent は、観測したイベントを持つ TracerEvent を作る。
func TracedEvent(e Event) TracerEvent { return TracerEvent{Event: &e} }

// TracerLost は、捨てた数の通知を持つ TracerEvent を作る。
func TracerLost(l LostEvents) TracerEvent { return TracerEvent{Lost: &l} }

// Validate は、Event と Lost のどちらか1つだけを持ち、Lost の Count が1以上であることを確かめる。
// 満たさないときは ErrInvalidArgument を包んで返す。Event の中身は確かめない（決まった検証はない）。
func (e TracerEvent) Validate() error {
	if (e.Event == nil) == (e.Lost == nil) {
		return fmt.Errorf("tracer event must carry exactly one of Event and Lost: %w", ErrInvalidArgument)
	}
	if e.Lost != nil {
		return e.Lost.Validate()
	}
	return nil
}

// BreakpointID はブレークポイントの ID。
type BreakpointID string

// Breakpoint は設定したブレークポイント。
type Breakpoint struct {
	ID       BreakpointID
	Location Location
}

// StopEvent は、ブレークポイントで処理が止まったことの通知。
type StopEvent struct {
	Breakpoint BreakpointID
	Goroutine  GoroutineID
	Time       time.Time
}

// Observation は、関連付けのルール（port.CorrelationRule）に渡す観測の1つ（docs/decisions/0030-service-access-events.md
// の案D）。ステップになるイベント（Event）と Service へのアクセス（Access）のどちらか1つだけを持つ和型。トレースの
// ステップとアクセスは StepID を共有するので、関連付けの結果はどちらの変種も同じように指せる。作るときは
// ObservedEvent か ObservedAccess を使う。
type Observation struct {
	Event  *Event
	Access *Access
}

// ObservedEvent は、イベントを持つ Observation を作る。
func ObservedEvent(e Event) Observation { return Observation{Event: &e} }

// ObservedAccess は、アクセスを持つ Observation を作る。
func ObservedAccess(a Access) Observation { return Observation{Access: &a} }

// Component は、観測したコンポーネントを返す。変種によらない項目。どちらも持たないときは空を返す。
func (o Observation) Component() ComponentName {
	switch {
	case o.Event != nil:
		return o.Event.Component
	case o.Access != nil:
		return o.Access.Component
	}
	return ""
}

// Time は、観測した時刻を返す。変種によらない項目。どちらも持たないときはゼロ値を返す。
func (o Observation) Time() time.Time {
	switch {
	case o.Event != nil:
		return o.Event.Time
	case o.Access != nil:
		return o.Access.Time
	}
	return time.Time{}
}

// Validate は、Event と Access のどちらか1つだけを持つことを確かめる。満たさないときは ErrInvalidArgument を
// 包んで返す。変種の中身は確かめない（Event に決まった検証はなく、Access は記録のときに NetEvent.Validate を通る）。
func (o Observation) Validate() error {
	if (o.Event == nil) == (o.Access == nil) {
		return fmt.Errorf("observation must carry exactly one of Event and Access: %w", ErrInvalidArgument)
	}
	return nil
}
