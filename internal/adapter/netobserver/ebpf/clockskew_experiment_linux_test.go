//go:build experiment && linux

package ebpf_test

// eBPF の Tracer（uprobe）と NetObserver（netfilter の BPF）の時刻を同じ軸に並べたときのずれを測る道具
// （0030 の「未確認の点」）。ふだんのテストではビルドしない（-tags experiment のときだけ）。root と nft が要る。
//
//	KAIDOKU_EXP_OUT=deltas.jsonl go test -tags experiment -run TestClockSkew -count=1 -v ./internal/adapter/netobserver/ebpf/
//
// testdata/clockskew は、1行ごとに mark を呼んですぐ Service の宛先（DNAT のルールで書き換える）へつなぐ。mark の
// 入口のイベントの時刻と、そのつなぎのアクセスの時刻の差を、呼んだ順に組にして出す。どちらの時刻もカーネルの
// bpf_ktime_get_ns を、取り付けたときに求めた壁時計との差で直したものなので、差は「mark からつなぐまでの本当の
// 時間」と「2つの直しの差」の和になる。本当の時間は、プログラムが mark を呼ぶ直前からつなぎ終わるまでに測った
// 時間（elapsed）より短いので、ずれがなければ 0 ≦ 差 ≦ elapsed になる。外れた回の数も出す。

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/netobserver/ebpf"
	tracer "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// skewCalls は mark を呼ぶ回数。
const skewCalls = 200

func TestClockSkew(t *testing.T) {
	requireNetns(t) // DNAT のルールと待ち受けを置く
	const node domain.ComponentName = "kube-proxy-0"
	observer := ebpf.New(ebpf.Config{Components: []domain.ComponentName{node}, Buffer: 4 * skewCalls})
	requireEBPF(t, observer, node)

	bin := buildClockSkew(t)
	cmd := exec.Command(bin, net.JoinHostPort(serviceIP, strconv.Itoa(servicePort)))
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	ctx := t.Context()
	ns, err := observer.Attach(ctx, node)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ns.Detach(ctx) }()
	ts, err := tracer.NewTracer(tracer.Config{EventBuffer: 4 * skewCalls}).Attach(ctx,
		domain.Process{Component: "clockskew", PID: cmd.Process.Pid, BinaryPath: bin})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ts.Detach(ctx) }()
	if err := contract.SetProbes(ctx, ts, []domain.Probe{{ID: "mark", Component: "clockskew", Function: "main.mark", Detail: domain.DetailStep}}); err != nil {
		t.Fatal(err)
	}

	lines := bufio.NewScanner(stdout)
	var marks, accesses []time.Time
	var elapsed []time.Duration
	for i := range skewCalls {
		if _, err := fmt.Fprintln(stdin, i); err != nil {
			t.Fatal(err)
		}
		var took int64
		if !lines.Scan() {
			t.Fatalf("call %d: the target exited", i)
		}
		if _, err := fmt.Sscanf(lines.Text(), "ok %d", &took); err != nil {
			t.Fatalf("call %d: the target answered %q", i, lines.Text())
		}
		elapsed = append(elapsed, time.Duration(took))
		marks = append(marks, next(t, ts.Events(), func(e domain.TracerEvent) (time.Time, bool) {
			if e.Event == nil {
				return time.Time{}, false
			}
			return e.Event.Time, true
		}))
		accesses = append(accesses, next(t, ns.Events(), func(e domain.NetEvent) (time.Time, bool) {
			if e.Access == nil {
				return time.Time{}, false
			}
			return e.Access.Time, true
		}))
		time.Sleep(5 * time.Millisecond)
	}
	deltas := make([]time.Duration, skewCalls)
	outside := 0
	for i := range deltas {
		deltas[i] = accesses[i].Sub(marks[i])
		if deltas[i] < 0 || deltas[i] > elapsed[i] {
			outside++
		}
	}
	writeDeltas(t, deltas, elapsed)
	sorted := slices.Clone(deltas)
	slices.Sort(sorted)
	q := func(p float64) time.Duration { return sorted[int(p*float64(len(sorted)-1))] }
	t.Logf("access - mark over %d calls: min %v, p50 %v, p99 %v, max %v; outside [0, elapsed]: %d",
		len(sorted), sorted[0], q(0.5), q(0.99), sorted[len(sorted)-1], outside)
}

// next は、ch から pick が受け取るものを1つ待って返す。受け取らないもの（捨てた数の知らせ）は飛ばす。
func next[T any](t *testing.T, ch <-chan T, pick func(T) (time.Time, bool)) time.Time {
	t.Helper()
	for {
		select {
		case e, ok := <-ch:
			if !ok {
				t.Fatal("the events closed")
			}
			if at, ok := pick(e); ok {
				return at
			}
		case <-time.After(10 * time.Second):
			t.Fatal("no event")
		}
	}
}

// writeDeltas は、KAIDOKU_EXP_OUT があれば、呼んだ順の差と、プログラムが測った時間（ナノ秒）を JSON Lines で書く。
func writeDeltas(t *testing.T, deltas, elapsed []time.Duration) {
	t.Helper()
	out := os.Getenv("KAIDOKU_EXP_OUT")
	if out == "" {
		return
	}
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	enc := json.NewEncoder(io.Writer(f))
	for i, d := range deltas {
		row := map[string]int64{"seq": int64(i), "access_minus_mark_ns": d.Nanoseconds(), "elapsed_ns": elapsed[i].Nanoseconds()}
		if err := enc.Encode(row); err != nil {
			t.Fatal(err)
		}
	}
}

func buildClockSkew(t *testing.T) string {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	out := filepath.Join(t.TempDir(), "clockskew")
	cmd := exec.Command("go", "build", "-o", out, ".")
	cmd.Dir = filepath.Join(filepath.Dir(file), "testdata", "clockskew")
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=", "CGO_ENABLED=0")
	if o, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build clockskew: %v\n%s", err, o)
	}
	return out
}
