// Package event は、tracer が書き出す tracepoint の記録の形を定める。
// Issue #3 のブランチ issue-3-goroutine の experiments/goroutine-corr/internal/event を写し、
// 初めの版の tracer の記録を読むための処理を外した。
package event

import (
	"bufio"
	"encoding/json"
	"io"
	"time"
)

// Event は tracepoint で1回止まったときの記録。
type Event struct {
	Seq int `json:"seq"`
	// Stop は Delve がプロセスを止めた回の番号。同じ回に止まったイベントどうしの前後は分からない。
	Stop   int       `json:"stop,omitempty"`
	Time   time.Time `json:"time"`
	Point  string    `json:"point"`
	Return bool      `json:"return,omitempty"`
	// GID は止まったスレッドが動かしていた goroutine の ID。
	GID int64 `json:"gid"`
	// GoStatement は goroutine を起こした go 文の位置（ファイル:行）。
	GoStatement string `json:"goStatement,omitempty"`
	// StartFunc は goroutine の最初の関数。
	StartFunc string `json:"startFunc,omitempty"`
	// Vars は tracepoint に設定した式と、その値。
	Vars map[string]string `json:"vars,omitempty"`
}

// ReadAll は JSON Lines の記録を読む。
func ReadAll(r io.Reader) ([]Event, error) {
	var evs []Event
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		if len(sc.Bytes()) == 0 {
			continue
		}
		var ev Event
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			return nil, err
		}
		evs = append(evs, ev)
	}
	return evs, sc.Err()
}
