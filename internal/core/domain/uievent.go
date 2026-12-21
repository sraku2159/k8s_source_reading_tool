package domain

import "time"

// UIEventKind は UI に配信するイベントの種類。ブラウザのタブごとに1本の接続を張り、種類で分ける。
type UIEventKind string

const (
	UIEventComponentState UIEventKind = "component-state"
	UIEventLog            UIEventKind = "log"
	UIEventTraceStep      UIEventKind = "trace-step"
	// UIEventTraceLoss は、記録の途中のトレースに捨てた数の知らせが加わったこと（Trace.Losses）。
	UIEventTraceLoss       UIEventKind = "trace-loss"
	UIEventCurrentPosition UIEventKind = "current-position"
	// UIEventClusterProgress は、実行環境の用意、ソースコードの取得、ビルド、起動などの手順の進み具合。
	UIEventClusterProgress UIEventKind = "cluster-progress"
	// UIEventBreakpointStopped は、ブレークポイントで処理が止まったこと。
	UIEventBreakpointStopped UIEventKind = "breakpoint-stopped"
	// UIEventBreakpointContinued は、止まっていた処理が続きを実行し始めたこと（デバッガを外して動き出したときも含む）。
	UIEventBreakpointContinued UIEventKind = "breakpoint-continued"
	// UIEventBreakpointChanged は、ブレークポイントの状態（準備中、設定済み、失敗）か、観測する箇所との重なりが変わったこと。
	UIEventBreakpointChanged UIEventKind = "breakpoint-changed"
)

// UIEventID は配信の中でのイベントの番号。続きから受け取るときに使う。1から増やす。
type UIEventID uint64

// UIEvent は UI に配信するイベント。Data は中心のパッケージが encoding/json で作った JSON。
type UIEvent struct {
	ID   UIEventID
	Kind UIEventKind
	Time time.Time
	Data []byte
}
