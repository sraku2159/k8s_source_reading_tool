//go:build experiment && linux

package ebpf_test

// #568 の受入条件の「記録の1回あたりのカーネルの時間が、空間を付ける前と比べて、16 バイトの読み出し1回ぶんしか
// 増えない」を測る道具。ふだんのテストではビルドしない（-tags experiment のときだけ）。root が要る。
//
//	go test -tags experiment -run TestSpacesKernelCost -count=1 -v ./internal/adapter/tracer/ebpf/
//
// bench の cost（experiments/memory-space/bench）を最適化したビルドで動かし、probe の入口に Tracer を付ける。
// kernel.bpf_stats_enabled を一時的に 1 にして、このプロセスが読み込んだ BPF のプログラムの run_time_ns と
// run_cnt（/proc/self/fdinfo）から、1回あたりのカーネルの時間を出す。空間を付ける前と比べるときは、
// expr の planStack が g.stack を読まないようにビルドし直して同じことをする（docs/experiments/0027-memory-space.md の追記）。

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	tracer "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/testtarget"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// costSeconds は bench cost を動かす秒数。
const costSeconds = 5

func TestSpacesKernelCost(t *testing.T) {
	requireEBPF(t)
	restore := enableBPFStats(t)
	defer restore()
	bin := buildBench(t, testtarget.Build{Optimized: true}, false)
	cmd := exec.Command(bin, "cost", strconv.Itoa(costSeconds))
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
	s, err := tracer.NewTracer(tracer.Config{}).Attach(ctx, domain.Process{Component: "bench", PID: cmd.Process.Pid, BinaryPath: bin})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := s.Detach(context.Background()); err != nil {
			t.Errorf("Detach: %v", err)
		}
	}()
	if err := contract.SetProbes(ctx, s, []domain.Probe{{ID: "probe", Component: "bench", Function: "main.probe", Detail: domain.DetailStep}}); err != nil {
		t.Fatal(err)
	}
	events := 0
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-s.Events():
				events++
			case <-ctx.Done():
				return
			}
		}
	}()
	sc := bufio.NewScanner(stdout)
	for sc.Scan() {
		t.Log(sc.Text())
	}
	runTime, runs := progStats(t)
	cancel()
	<-done
	if runs == 0 {
		t.Fatal("no BPF program ran")
	}
	t.Logf("kernel: %d runs, %.1f ns per run; %d events read", runs, float64(runTime)/float64(runs), events)
}

// enableBPFStats は kernel.bpf_stats_enabled を 1 にし、元に戻す関数を返す。
func enableBPFStats(t *testing.T) func() {
	t.Helper()
	const p = "/proc/sys/kernel/bpf_stats_enabled"
	old, err := os.ReadFile(p)
	if err != nil {
		t.Skipf("bpf stats: %v", err)
	}
	if err := os.WriteFile(p, []byte("1"), 0o644); err != nil {
		t.Skipf("bpf stats: %v", err)
	}
	return func() { _ = os.WriteFile(p, old, 0o644) }
}

// progStats は、このプロセスが開いている BPF のプログラムの run_time_ns と run_cnt の合計を返す。
func progStats(t *testing.T) (runTime, runs uint64) {
	t.Helper()
	infos, err := filepath.Glob("/proc/self/fdinfo/*")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range infos {
		b, err := os.ReadFile(p)
		if err != nil || !strings.Contains(string(b), "prog_type:") {
			continue
		}
		for _, line := range strings.Split(string(b), "\n") {
			k, v, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			n, _ := strconv.ParseUint(strings.TrimSpace(v), 10, 64)
			switch k {
			case "run_time_ns":
				runTime += n
			case "run_cnt":
				runs += n
			}
		}
	}
	return runTime, runs
}
