//go:build experiment && linux

package delve_test

// 実験のための道具（スナップショットの通し、Issue #225）。ふだんのテストではビルドしない（-tags experiment のときだけ）。
// 動いているコンポーネントのプロセスを、コンテナのエージェント（internal/adapter/agent の Freeze、Dump、バイナリの複製、Thaw）
// と同じ順で止めてダンプを取り、動かしてから、delve.CoreOpener（dlv core）で開いて読む。かかった時間を JSON で書き出す。
//
//	KAIDOKU_EXP_TARGETS='kube-scheduler=<pid>=<バイナリ>;...' KAIDOKU_EXP_DIR=<ダンプを置くディレクトリ> \
//	KAIDOKU_EXP_OUT=snap.json KAIDOKU_EXP_COPY=inside|after KAIDOKU_EXP_FIND='kube-scheduler=scheduleOne;...' \
//	KAIDOKU_DLV=<dlv v1.27.2> KAIDOKU_DLV126=<dlv v1.26.3> go test -tags experiment -run TestSnapshotEndToEnd -count=1 -timeout 0 ./internal/adapter/delve/
//
// KAIDOKU_EXP_COPY が inside なら、エージェントと同じく止めているあいだにバイナリを複製する。after なら動かしてから複製する。
// バージョンの表（version.go）が v1.27.2 を選べば KAIDOKU_DLV を、v1.26.3 を選べば KAIDOKU_DLV126 を使う。
// 渡されていないバージョンを選ぶコンポーネントは開かない（開けなかったと書く）。

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/procdump"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

type expTarget struct {
	component string
	pid       int
	binary    string
}

type expDump struct {
	Component    string  `json:"component"`
	DumpSec      float64 `json:"dump_sec"`
	CopySec      float64 `json:"copy_sec"`
	ApparentSize int64   `json:"apparent_bytes"`
	DiskBytes    int64   `json:"disk_bytes"`
	BinaryBytes  int64   `json:"binary_bytes"`
}

type expOpen struct {
	Component     string  `json:"component"`
	Error         string  `json:"error,omitempty"`
	OpenSec       float64 `json:"open_sec"`
	GoroutinesSec float64 `json:"goroutines_sec"`
	Goroutines    int     `json:"goroutines"`
	Find          string  `json:"find,omitempty"`
	Found         int64   `json:"found_goroutine,omitempty"`
	FoundFunction string  `json:"found_function,omitempty"`
	Scanned       int     `json:"scanned"`
	ScanSec       float64 `json:"scan_sec"`
	StackSec      float64 `json:"stack_sec,omitempty"`
	Frames        int     `json:"frames,omitempty"`
	Values        int     `json:"values,omitempty"`
	LoadedRef     bool    `json:"loaded_ref,omitempty"`
}

type expResult struct {
	Copy      string    `json:"copy"`
	FreezeSec float64   `json:"freeze_sec"` // SIGSTOP を送ってから、すべて止まったと確かめるまで
	PausedSec float64   `json:"paused_sec"` // 止め始めてから、すべて動かすまで
	Dumps     []expDump `json:"dumps"`
	Opens     []expOpen `json:"opens"`
}

func parseExpTargets(t *testing.T, spec string) []expTarget {
	var out []expTarget
	for _, item := range strings.Split(spec, ";") {
		f := strings.Split(item, "=")
		if len(f) != 3 {
			t.Fatalf("target %q: want component=pid=binary", item)
		}
		pid, err := strconv.Atoi(f[1])
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, expTarget{component: f[0], pid: pid, binary: f[2]})
	}
	return out
}

func parseFind(spec string) map[string]string {
	out := map[string]string{}
	for _, item := range strings.Split(spec, ";") {
		if c, f, ok := strings.Cut(item, "="); ok {
			out[c] = f
		}
	}
	return out
}

func copyBinary(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func since(t0 time.Time) float64 { return time.Since(t0).Seconds() }

func TestSnapshotEndToEnd(t *testing.T) {
	spec, dir, outPath := os.Getenv("KAIDOKU_EXP_TARGETS"), os.Getenv("KAIDOKU_EXP_DIR"), os.Getenv("KAIDOKU_EXP_OUT")
	if spec == "" || dir == "" || outPath == "" {
		t.Skip("KAIDOKU_EXP_TARGETS, KAIDOKU_EXP_DIR and KAIDOKU_EXP_OUT are not set")
	}
	mode := os.Getenv("KAIDOKU_EXP_COPY")
	if mode != "inside" && mode != "after" {
		t.Fatalf("KAIDOKU_EXP_COPY must be inside or after, got %q", mode)
	}
	targets := parseExpTargets(t, spec)
	find := parseFind(os.Getenv("KAIDOKU_EXP_FIND"))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	d := procdump.New(procdump.Config{})
	pids := make([]int, len(targets))
	for i, tg := range targets {
		pids[i] = tg.pid
	}
	res := expResult{Copy: mode}
	copyAll := func() {
		for i, tg := range targets {
			t0 := time.Now()
			if err := copyBinary(tg.binary, filepath.Join(dir, tg.component+".bin")); err != nil {
				t.Errorf("copy %s: %v", tg.component, err)
			}
			res.Dumps[i].CopySec = since(t0)
		}
	}

	start := time.Now()
	if err := d.Freeze(ctx, pids); err != nil {
		_ = d.Thaw(ctx, pids)
		t.Fatalf("Freeze: %v", err)
	}
	res.FreezeSec = since(start)
	for _, tg := range targets {
		t0 := time.Now()
		err := d.Dump(ctx, tg.pid, filepath.Join(dir, tg.component+".core"))
		res.Dumps = append(res.Dumps, expDump{Component: tg.component, DumpSec: since(t0)})
		if err != nil {
			_ = d.Thaw(ctx, pids)
			t.Fatalf("Dump %s: %v", tg.component, err)
		}
	}
	if mode == "inside" {
		copyAll()
	}
	if err := d.Thaw(ctx, pids); err != nil {
		t.Fatalf("Thaw: %v", err)
	}
	res.PausedSec = since(start)
	if mode == "after" {
		copyAll()
	}
	for i, tg := range targets {
		var st syscall.Stat_t
		if err := syscall.Stat(filepath.Join(dir, tg.component+".core"), &st); err == nil {
			res.Dumps[i].ApparentSize, res.Dumps[i].DiskBytes = st.Size, st.Blocks*512
		}
		if fi, err := os.Stat(tg.binary); err == nil {
			res.Dumps[i].BinaryBytes = fi.Size()
		}
	}

	dlvs := map[string]string{"v1.27.2": os.Getenv("KAIDOKU_DLV"), "v1.26.3": os.Getenv("KAIDOKU_DLV126")}
	opener := delve.NewCoreOpener(delve.Config{
		Launcher: func(version string) []string {
			if p := dlvs[version]; p != "" {
				return []string{p}
			}
			return []string{"/nonexistent/dlv-" + version} // 手元にないバージョンは開かない
		},
		StartTimeout: 5 * time.Minute,
	})
	for _, tg := range targets {
		o := expOpen{Component: tg.component, Find: find[tg.component]}
		t0 := time.Now()
		v, err := opener.OpenDump(ctx, filepath.Join(dir, tg.component+".core"), filepath.Join(dir, tg.component+".bin"))
		o.OpenSec = since(t0)
		if err != nil {
			o.Error = err.Error()
			res.Opens = append(res.Opens, o)
			continue
		}
		t0 = time.Now()
		gs, err := v.Goroutines(ctx)
		o.GoroutinesSec, o.Goroutines = since(t0), len(gs)
		if err != nil {
			o.Error = err.Error()
		}
		if o.Find != "" {
			// 目印の関数をスタックに持つ goroutine を、ID の小さいものから探す（2分まで）。
			scan := time.Now()
			for _, g := range gs {
				if time.Since(scan) > 2*time.Minute {
					break
				}
				o.Scanned++
				t0 = time.Now()
				frames, values, err := v.Stack(ctx, g.ID, 0)
				if err != nil {
					o.Error = err.Error()
					break
				}
				i := slices.IndexFunc(frames, func(f domain.Frame) bool { return strings.Contains(f.Function, o.Find) })
				if i < 0 {
					continue
				}
				o.StackSec = since(t0)
				o.Found, o.FoundFunction, o.Frames = int64(g.ID), frames[i].Function, len(frames)
				for _, fv := range values {
					o.Values += len(fv.Args) + len(fv.Locals)
				}
				if ref, ok := firstUnopened(values); ok {
					if _, err := v.LoadValue(ctx, ref); err == nil {
						o.LoadedRef = true
					}
				}
				break
			}
			o.ScanSec = since(scan)
		}
		_ = v.Close(ctx)
		res.Opens = append(res.Opens, o)
	}

	f, err := os.Create(outPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	if err := enc.Encode(res); err != nil {
		t.Fatal(err)
	}
}

func firstUnopened(values []domain.FrameValues) (domain.ValueRef, bool) {
	for _, fv := range values {
		for _, vs := range [][]domain.Value{fv.Args, fv.Locals} {
			for _, v := range vs {
				if v.Ref != "" {
					return v.Ref, true
				}
			}
		}
	}
	return "", false
}
