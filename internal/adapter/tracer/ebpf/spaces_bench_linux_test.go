//go:build linux

package ebpf_test

// #568 の受入条件の「試験用のプログラム（experiments/memory-space/bench）の値の空間が、0027 の正解と合う」を、
// eBPF の Tracer で確かめる。bench の check は、probe を呼ぶたびに渡したアドレスと正解の空間を JSON で1行ずつ出す
// （experiments/memory-space/README.md）。Tracer が probePtr（probe と同じ値をすべて unsafe.Pointer で受け取る関数）の入口で記録した引数の空間と、その正解を、呼んだ順に照らす。
// 照らし方は experiments/memory-space/verify.py の b（案B の決まり）と同じにする。

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	tracer "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/testtarget"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// benchCalls は、bench が probe を呼ぶ回数。再帰の回数（seq*37%200）が 0 から 199 まで一回りするように 200 にする。
const benchCalls = 200

// benchRow は bench check の1行（experiments/memory-space/bench/main.go の row）。
type benchRow struct {
	Seq    int       `json:"seq"`
	Depth  int       `json:"depth"`
	Addrs  [9]string `json:"addrs"`
	Labels [9]string `json:"labels"`
}

// benchWant は、bench の正解のラベルを、案B で probe の引数が指す先の空間にしたもの（verify.py の want_b）。
// ほかの goroutine のスタックはヒープのアリーナの中に取られるので heap、nil はポインタの先がないので分からない。
var benchWant = map[string]domain.Space{
	"data": domain.SpaceData, "bss": domain.SpaceBSS, "heap": domain.SpaceHeap, "stack": domain.SpaceStack,
	"rodata": domain.SpaceRodata, "text": domain.SpaceText, "other": domain.SpaceOther,
	"other-stack": domain.SpaceHeap, "nil": domain.SpaceUnknown,
}

func benchSource() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "..", "..", "experiments", "memory-space", "bench")
}

// buildBench は bench を、testtarget と同じ組み合わせ（Go のバージョンと、-N -l か最適化か）でビルドする。pie なら
// 位置に依らない実行ファイル（-buildmode=pie）にする。読み込まれるアドレスがずれるので、セクションのアドレスに bias を足す。
func buildBench(t *testing.T, b testtarget.Build, pie bool) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "bench")
	args := []string{"build", "-o", out}
	if pie {
		args = append(args, "-buildmode=pie")
	}
	if !b.Optimized {
		args = append(args, "-gcflags=all=-N -l")
	}
	cmd := exec.Command("go", append(args, ".")...)
	cmd.Dir = benchSource()
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=", "CGO_ENABLED=0")
	if b.Toolchain != "" {
		cmd.Env = append(cmd.Env, "GOTOOLCHAIN="+b.Toolchain)
	}
	if o, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build bench: %v\n%s", err, o)
	}
	return out
}

func TestSpacesMatchBench(t *testing.T) {
	requireEBPF(t)
	for _, b := range testtarget.Builds() {
		t.Run(b.String(), func(t *testing.T) { spacesMatchBench(t, buildBench(t, b, false)) })
	}
	pie := testtarget.Build{Optimized: true}
	t.Run(pie.String()+"/pie", func(t *testing.T) { spacesMatchBench(t, buildBench(t, pie, true)) })
}

func spacesMatchBench(t *testing.T, bin string) {
	// Tracer はイベントを受け取ったあとで、対象のメモリを読んで空間を決める。先に bench が終わると読めず、
	// 最後のほうの「other」が分からない（空）になるので、イベントを読み切るまで bench を生かしておく（hold）。
	cmd := exec.Command(bin, "check", strconv.Itoa(benchCalls), "hold")
	if _, err := cmd.StdinPipe(); err != nil { // Cleanup の Wait が閉じる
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
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	// bench は1秒待ってから probe を呼び始める（記録の道具が付くのを待つ）。その間に付けて置く。
	s, err := tracer.NewTracer(tracer.Config{EventBuffer: benchCalls}).Attach(ctx,
		domain.Process{Component: "bench", PID: cmd.Process.Pid, BinaryPath: bin})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := s.Detach(context.Background()); err != nil {
			t.Errorf("Detach: %v", err)
		}
	}()
	if err := contract.SetProbes(ctx, s, []domain.Probe{{ID: "probePtr", Component: "bench", Function: "main.probePtr", Detail: domain.DetailStep}}); err != nil {
		t.Fatal(err)
	}
	var rows []benchRow
	sc := bufio.NewScanner(stdout)
	for len(rows) < benchCalls && sc.Scan() {
		var r benchRow
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatalf("bench printed %q: %v", sc.Text(), err)
		}
		rows = append(rows, r)
	}
	if len(rows) != benchCalls {
		t.Fatalf("bench printed %d rows, want %d", len(rows), benchCalls)
	}
	// bench は呼び終えている。残りのイベントを読み切る。
	var events []domain.Event
	for len(events) < benchCalls {
		select {
		case te := <-s.Events():
			e := eventOf(t, te)
			events = append(events, e)
			continue
		case <-time.After(contract.WaitTimeout):
		}
		break
	}
	// 付ける前に呼んだ回は記録されない。最初のイベントに合う行から、呼んだ順に照らす。
	skip := slices.IndexFunc(rows, func(r benchRow) bool { return len(events) > 0 && sameAddrs(r, events[0]) })
	switch {
	case skip < 0:
		t.Fatalf("the first event %+v matches no row of bench", events[0])
	case len(events) != benchCalls-skip:
		t.Fatalf("got %d events after skipping %d calls before attaching, want %d", len(events), skip, benchCalls-skip)
	case skip > benchCalls/2:
		t.Fatalf("missed %d of %d calls before attaching", skip, benchCalls)
	}
	mismatch := 0
	for i, e := range events {
		r := rows[skip+i]
		args := e.Values[0].Args
		if !sameAddrs(r, e) {
			t.Errorf("seq %d: the event's arguments %v are not what bench passed %v", r.Seq, texts(args), r.Addrs)
		}
		for j, v := range args {
			want := benchWant[r.Labels[j]]
			if v.Space != domain.SpaceRegister || v.PointsTo != want {
				mismatch++
				if mismatch <= 5 {
					t.Errorf("seq %d (depth %d): %s (%s, %s) is in %q and points to %q, want register and %q",
						r.Seq, r.Depth, v.Name, r.Labels[j], r.Addrs[j], v.Space, v.PointsTo, want)
				}
			}
			if err := v.CheckSpaces(); err != nil {
				t.Errorf("seq %d: %v", r.Seq, err)
			}
			// unsafe.Pointer の型名は、Go の書き方どおりに出す（#716）。
			if v.Type != "unsafe.Pointer" || v.Text != "nil" && !strings.HasPrefix(v.Text, "(unsafe.Pointer)(0x") {
				t.Errorf("seq %d: %s has type %q and text %q, want unsafe.Pointer", r.Seq, v.Name, v.Type, v.Text)
			}
		}
	}
	if mismatch > 0 {
		t.Errorf("%d of %d arguments did not match", mismatch, 9*len(events))
	}
	t.Logf("checked %d calls (skipped %d before attaching)", len(events), skip)
}

// benchAddr は、probePtr の引数の値の文字列（"(unsafe.Pointer)(0x6c7920)" や "nil"）からアドレスを取り出す。
var benchAddr = regexp.MustCompile(`0x[0-9a-f]+`)

// sameAddrs は、イベントの probePtr の引数が、bench が出したアドレスと同じなら true。スタックのアドレスは、出してから
// 呼ぶまでにスタックが伸びて写ることがあるので比べない（verify.py と同じ）。
func sameAddrs(r benchRow, e domain.Event) bool {
	if len(e.Values) == 0 || len(e.Values[0].Args) != len(r.Addrs) {
		return false
	}
	for i, v := range e.Values[0].Args {
		got := benchAddr.FindString(v.Text)
		if v.Text == "nil" {
			got = "0x0"
		}
		if r.Labels[i] != "stack" && got != r.Addrs[i] {
			return false
		}
	}
	return true
}

func texts(vs []domain.Value) []string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = v.Text
	}
	return out
}
