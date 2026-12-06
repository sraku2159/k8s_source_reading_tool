// Package metrics は、run.sh が書くプロセスの CPU とメモリの記録（proc.txt）と、
// 追跡の側が書く命中回数の記録（snapshots.tsv）を読む。
package metrics

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// ProcSample は、ある時点のプロセス1つの CPU 時間とメモリ。
type ProcSample struct {
	Time  time.Time
	Pid   int
	Ticks uint64 // utime + stime（CLK_TCK 分の1秒）
	RSSKB uint64
	HWMKB uint64
}

// Procs は、ラベルごと、プロセスの名前ごとの記録。
type Procs map[string]map[string]ProcSample

// ParseProc は proc.txt を読む。1行は
// 「<ラベル> <時刻> <名前> <pid> <utime> <stime> <VmRSS kB> <VmHWM kB>」。
// プロセスがなかったときの行（pid が「-」）は読み飛ばす。
func ParseProc(r io.Reader) (Procs, error) {
	out := Procs{}
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		f := strings.Fields(sc.Text())
		if len(f) == 0 {
			continue
		}
		if len(f) != 8 {
			return nil, fmt.Errorf("proc line %d: %d fields", n, len(f))
		}
		if f[3] == "-" {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, f[1])
		if err != nil {
			return nil, fmt.Errorf("proc line %d: %w", n, err)
		}
		var v [5]uint64
		for i, s := range f[3:] {
			if v[i], err = strconv.ParseUint(s, 10, 64); err != nil {
				return nil, fmt.Errorf("proc line %d: %w", n, err)
			}
		}
		if out[f[0]] == nil {
			out[f[0]] = map[string]ProcSample{}
		}
		out[f[0]][f[2]] = ProcSample{Time: t, Pid: int(v[0]), Ticks: v[1] + v[2], RSSKB: v[3], HWMKB: v[4]}
	}
	return out, sc.Err()
}

// CPUPercent は、2つの時点のあいだの平均の CPU 使用率（1つの CPU を100%とする）。
// pid が変わったとき（プロセスが起動し直したとき）は ok が false。
func CPUPercent(a, b ProcSample, clkTck int) (pct float64, ok bool) {
	wall := b.Time.Sub(a.Time).Seconds()
	if a.Pid != b.Pid || wall <= 0 || b.Ticks < a.Ticks || clkTck <= 0 {
		return 0, false
	}
	return float64(b.Ticks-a.Ticks) / float64(clkTck) / wall * 100, true
}

// Snapshot は、追跡の側が SIGUSR1 で書いた記録のある時点の値。
type Snapshot struct {
	Time   time.Time
	Values map[string]uint64 // "<プロセス>/<項目>" → 値
}

// ParseSnapshots は snapshots.tsv（ラベル、時刻、プロセス、項目、値）を読む。
func ParseSnapshots(r io.Reader) (map[string]Snapshot, error) {
	out := map[string]Snapshot{}
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		f := strings.Split(sc.Text(), "\t")
		if len(f) != 5 {
			return nil, fmt.Errorf("snapshot line %d: %d fields", n, len(f))
		}
		t, err := time.Parse(time.RFC3339Nano, f[1])
		if err != nil {
			return nil, fmt.Errorf("snapshot line %d: %w", n, err)
		}
		v, err := strconv.ParseUint(f[4], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("snapshot line %d: %w", n, err)
		}
		s, ok := out[f[0]]
		if !ok {
			s = Snapshot{Time: t, Values: map[string]uint64{}}
		}
		s.Values[f[2]+"/"+f[3]] = v
		out[f[0]] = s
	}
	return out, sc.Err()
}

// Delta は、2つのラベルのあいだの値の増え方を返す。どちらかに値がないときは ok が false。
func Delta(snaps map[string]Snapshot, from, to, key string) (d uint64, secs float64, ok bool) {
	a, okA := snaps[from]
	b, okB := snaps[to]
	if !okA || !okB {
		return 0, 0, false
	}
	va, okA := a.Values[key]
	vb, okB := b.Values[key]
	if !okA || !okB || vb < va {
		return 0, 0, false
	}
	return vb - va, b.Time.Sub(a.Time).Seconds(), true
}
