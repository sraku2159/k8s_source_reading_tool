// Package schedlog は kube-scheduler のログ（klog のテキスト形式）のうち、Pod を表す pod="namespace/name" を持つ行を読む。
package schedlog

import (
	"bufio"
	"io"
	"regexp"
)

// Line は Pod を表す値を持つログの1行。
type Line struct {
	// No はファイルの中の行番号（1から）。
	No int
	// Time は klog の時刻（年とタイムゾーンを持たない。例: 1206 21:57:25.238685）。
	Time string
	// Source は出力したソースの位置（例: schedule_one.go:123）。
	Source  string
	Message string
	// Pod は namespace/name。
	Pod string
}

var (
	lineRE = regexp.MustCompile(`^[IWE](\d{4} \d{2}:\d{2}:\d{2}\.\d{6})\s+\d+ ([^\]]+)\] "((?:[^"\\]|\\.)*)"(.*)$`)
	podRE  = regexp.MustCompile(`\bpod="([^"]+)"`)
)

// ReadAll は pod="..." を持つ行だけを読む。
func ReadAll(r io.Reader) ([]Line, error) {
	var out []Line
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	n := 0
	for sc.Scan() {
		n++
		m := lineRE.FindStringSubmatch(sc.Text())
		if m == nil {
			continue
		}
		p := podRE.FindStringSubmatch(m[4])
		if p == nil {
			continue
		}
		out = append(out, Line{No: n, Time: m[1], Source: m[2], Message: m[3], Pod: p[1]})
	}
	return out, sc.Err()
}
