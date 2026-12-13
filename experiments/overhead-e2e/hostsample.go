//go:build experiment && linux

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

// hostSample は、ある時点のホストと追跡するプロセスの様子。追跡なしの回が延びた理由を探すために、組の時刻と並べて読む。
type hostSample struct {
	Time    time.Time `json:"time"`
	Load1   float64   `json:"load1"`
	CPU     cpuTicks  `json:"cpu"`
	Process []procCPU `json:"process"`
}

// cpuTicks は /proc/stat の cpu 行の合計（単位は USER_HZ のティック）。
type cpuTicks struct {
	Busy, Idle, IOWait, Steal uint64
}

// procCPU は、1つのプロセスの CPU 時間（utime+stime、ティック）と RSS（ページ）。
type procCPU struct {
	Component string `json:"component"`
	Ticks     uint64 `json:"ticks"`
	RSSPages  uint64 `json:"rssPages"`
}

// sampleHost は、interval ごとに targets のプロセスとホストの様子を w に JSONL で書く。ctx が終わると止まる。
func sampleHost(ctx context.Context, w io.Writer, targets staticTargets, interval time.Duration) {
	enc := json.NewEncoder(w)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		_ = enc.Encode(readHost(targets))
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func readHost(targets staticTargets) hostSample {
	s := hostSample{Time: time.Now(), Load1: readLoad1(), CPU: readCPU()}
	for _, tg := range targets {
		ticks, rss := readProc(tg.Process.PID)
		s.Process = append(s.Process, procCPU{Component: string(tg.Process.Component), Ticks: ticks, RSSPages: rss})
	}
	return s
}

func readLoad1() float64 {
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return -1
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return -1
	}
	v, _ := strconv.ParseFloat(f[0], 64)
	return v
}

// readCPU は /proc/stat の最初の行（cpu の合計）を読む。列は user nice system idle iowait irq softirq steal。
func readCPU() cpuTicks {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return cpuTicks{}
	}
	line, _, _ := strings.Cut(string(b), "\n")
	f := strings.Fields(line)
	if len(f) < 9 {
		return cpuTicks{}
	}
	v := make([]uint64, 8)
	for i := range v {
		v[i], _ = strconv.ParseUint(f[i+1], 10, 64)
	}
	return cpuTicks{Busy: v[0] + v[1] + v[2] + v[5] + v[6], Idle: v[3], IOWait: v[4], Steal: v[7]}
}

// readProc は /proc/<pid>/stat の utime+stime と rss を読む。comm に空白があってもよいように、最後の ')' の後ろから数える。
func readProc(pid int) (ticks, rss uint64) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, 0
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return 0, 0
	}
	f := strings.Fields(s[i+1:])
	// ')' の後ろの最初の列は state（3列目）。utime は14列目、stime は15列目、rss は24列目。
	if len(f) < 22 {
		return 0, 0
	}
	ut, _ := strconv.ParseUint(f[11], 10, 64)
	st, _ := strconv.ParseUint(f[12], 10, 64)
	rss, _ = strconv.ParseUint(f[21], 10, 64)
	return ut + st, rss
}
