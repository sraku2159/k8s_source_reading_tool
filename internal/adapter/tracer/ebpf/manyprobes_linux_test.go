//go:build linux

package ebpf_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tracer "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/uprobe"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// widelyInlined は、最適化すると、小さな関数 main.step が sites か所に埋め込まれるプログラムをビルドし、そのパスを返す。プログラムは、
// 標準入力の1行ごとに main.answer を1回呼ぶ。
func widelyInlined(t *testing.T, sites int) string {
	t.Helper()
	const perFunc = 100 // 大きすぎる関数には埋め込まれないので、呼び出し側を分ける
	var calls, funcs strings.Builder
	for i := 0; i*perFunc < sites; i++ {
		fmt.Fprintf(&calls, "\tn = f%d(n)\n", i)
		fmt.Fprintf(&funcs, "\n//go:noinline\nfunc f%d(n uint64) uint64 {\n%s\treturn n\n}\n", i, strings.Repeat("\tn = step(n)\n", perFunc))
	}
	src := `package main

import (
	"bufio"
	"fmt"
	"os"
)

func step(n uint64) uint64 { return n ^ n<<3 }

//go:noinline
func answer(line string) {
	n := uint64(len(line))
` + calls.String() + `	fmt.Println(line, n)
}

func main() {
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		answer(sc.Text())
	}
}
` + funcs.String()
	dir := t.TempDir()
	for name, text := range map[string]string{"main.go": src, "go.mod": "module target\n\ngo 1.24\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(dir, "target")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=", "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build the target: %v\n%s", err, out)
	}
	return bin
}

// 観測する位置の合計が、カーネルに置ける数を超えたら、置けない定義だけを理由と一緒に外し、残りの定義で観測する。最適化したビルドでは、
// 小さな関数が数千か所に埋め込まれるので、1つの定義でも超えることがある。
func TestSetProbesSkipsOnlyWhatDoesNotFit(t *testing.T) {
	requireEBPF(t)
	tg := startBinary(t, widelyInlined(t, uprobe.MaxProbes+100))
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	s, err := tracer.NewTracer(tracer.Config{}).Attach(ctx, tg.process)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := s.Detach(context.WithoutCancel(ctx)); err != nil {
			t.Error(err)
		}
	}()
	step := domain.Probe{ID: "step", Component: "target", Function: "main.step", Detail: domain.DetailStep}
	answer := domain.Probe{ID: "answer", Component: "target", Function: "main.answer", Detail: domain.DetailStep}
	rejected, err := s.SetProbes(ctx, []domain.Probe{step, answer})
	if err != nil {
		t.Fatalf("SetProbes: %v", err)
	}
	if len(rejected) != 1 || rejected[0].ID != step.ID || rejected[0].Cause != domain.RejectTooManyProbes {
		t.Errorf("rejected %+v, want only %q as too many probes", rejected, step.ID)
	}
	tg.send(t, "web")
	select {
	case te := <-s.Events():
		if e := eventOf(t, te); e.Probe != answer.ID {
			t.Errorf("got an event of %q, want %q", e.Probe, answer.ID)
		}
	case <-time.After(contract.WaitTimeout):
		t.Fatal("the remaining probe was not observed")
	}
}
