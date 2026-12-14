// Package linemap は、書き換えの前と後で、同じファイルの行番号を対応させる（docs/experiments/0026-source-edit.md）。
//
// 入力は `git diff -U0` の1つのファイルの差分の hunk の見出し（@@ -a,b +c,d @@）だけを使う。変えていない行は、
// それより前の hunk で増えた行と減った行の差だけずらす。変えた行（消した行と書き換えた行）は、対応する行がないと
// 返す。観測やブレークポイントを書き換えのあとのバイナリに置き直すとき、前後のトレースの位置を並べるときに使う。
package linemap

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Hunk は差分の1つのまとまり。Old と New は1から数える最初の行、OldLen と NewLen は行の数。
// 行を足しただけの hunk は OldLen が0で、Old はその直前の行を指す（git の決まり）。消しただけなら NewLen が0。
type Hunk struct {
	Old, OldLen, New, NewLen int
}

var header = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

// Parse は `git diff -U0` の出力から hunk の見出しを読む。1つのファイルの差分を渡す。
func Parse(diff string) ([]Hunk, error) {
	var hunks []Hunk
	for line := range strings.SplitSeq(diff, "\n") {
		m := header.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		n := func(s string) int {
			if s == "" {
				return 1
			}
			v, _ := strconv.Atoi(s)
			return v
		}
		hunks = append(hunks, Hunk{Old: n(m[1]), OldLen: n(m[2]), New: n(m[3]), NewLen: n(m[4])})
	}
	for i := 1; i < len(hunks); i++ {
		if hunks[i].Old <= hunks[i-1].Old {
			return nil, fmt.Errorf("hunks are not in order: %+v then %+v", hunks[i-1], hunks[i])
		}
	}
	return hunks, nil
}

// Forward は、書き換えの前の行 line を、書き換えのあとの行に移す。変えた行なら ok が false。
func Forward(hunks []Hunk, line int) (int, bool) {
	delta := 0
	for _, h := range hunks {
		start, end := h.Old, h.Old+h.OldLen // [start, end) が変えた行。OldLen が0なら変えた行はない。
		if h.OldLen == 0 {
			start, end = h.Old+1, h.Old+1
		}
		if line < start {
			break
		}
		if line < end {
			return 0, false
		}
		delta += h.NewLen - h.OldLen
	}
	return line + delta, true
}

// Backward は、書き換えのあとの行 line を、書き換えの前の行に戻す。書き換えで足した行や変えた行なら ok が false。
func Backward(hunks []Hunk, line int) (int, bool) {
	inv := make([]Hunk, len(hunks))
	for i, h := range hunks {
		inv[i] = Hunk{Old: h.New, OldLen: h.NewLen, New: h.Old, NewLen: h.OldLen}
	}
	return Forward(inv, line)
}
