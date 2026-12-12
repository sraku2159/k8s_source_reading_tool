// Package event は tracer が書き出す1行（tracepoint で止まった1回）の形を決める。
package event

import "time"

// Event は tracepoint で止まった1回の記録。
type Event struct {
	Proc        string            `json:"proc"`
	Seq         int               `json:"seq"`
	Stop        int               `json:"stop"`
	Time        time.Time         `json:"time"`
	Point       string            `json:"point"`
	Return      bool              `json:"return,omitempty"`
	GID         int64             `json:"gid"`
	GoStatement string            `json:"goStatement,omitempty"`
	StartFunc   string            `json:"startFunc,omitempty"`
	Vars        map[string]string `json:"vars"`
}
