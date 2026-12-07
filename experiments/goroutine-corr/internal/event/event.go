// Package event は、tracer が書き出す tracepoint の記録の形を定める。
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
		// 初めの版の tracer は止めた回の番号を書かなかったので、時刻で代える（同じ回のイベントは同じ時刻を持つ）。
		if ev.Stop == 0 {
			if len(evs) > 0 && evs[len(evs)-1].Time.Equal(ev.Time) {
				ev.Stop = evs[len(evs)-1].Stop
			} else {
				ev.Stop = len(evs) + 1
			}
		}
		// 初めの版の tracer は空の文字列を `""` と書いていたので、空の文字列にそろえる。
		for k, v := range ev.Vars {
			if v == `""` {
				ev.Vars[k] = ""
			}
		}
		evs = append(evs, ev)
	}
	return evs, sc.Err()
}
