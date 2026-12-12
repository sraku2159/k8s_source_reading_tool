package domain

import "time"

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
}

// FrameValues は1つのフレームの引数とローカル変数。
type FrameValues struct {
	Args   []Value
	Locals []Value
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
type Probe struct {
	ID        ProbeID
	Component ComponentName
	// Function は関数のシンボル（例: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment）。
	Function string
	Detail   DetailLevel
	// Condition は、観測する条件の式。空なら常に観測する。
	Condition string
	// Extract は、関連付けのために取り出す値の式。
	Extract []Extraction
	// StepKind はトレースに出すステップの種類（例: apiserver-create、etcd-write）。
	StepKind string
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
	// Extracted は Probe.Extract で取り出した値（名前から値）。
	Extracted map[string]string
	// Lost が 0 より大きいとき、このイベントは観測の代わりに、この位置で捨てたイベントの数を表す。
	// 読み手が遅れて、追跡の方式が溜めきれなかったときに出す。Component と Time だけを持ち、ほかは空にする。
	// 受け取った側は、ここに抜けがあることをトレースに残す（関連付けられなかった処理として扱う）。
	Lost int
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
