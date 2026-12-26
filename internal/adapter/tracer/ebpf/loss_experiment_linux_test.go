//go:build experiment && linux

package ebpf_test

// 記録中のイベントの取りこぼしを測る道具（docs/experiments/0028-event-loss.md）。ふだんのテストではビルドしない
// （-tags experiment のときだけ）。root が要る。
//
//	go test -tags experiment -run TestEventLoss -count=1 -v ./internal/adapter/tracer/ebpf/
//
// experiments/event-loss/target を -N -l でビルドし、KAIDOKU_LOSS_GOROUTINES 個（デフォルト 4）の goroutine に handle を
// KAIDOKU_LOSS_SECONDS 秒（デフォルト 5）呼ばせる。KAIDOKU_LOSS_RATE を書くと、goroutine ごとの1秒あたりの回数をそれに
// 合わせる（書かなければ待たずに呼び続ける）。KAIDOKU_LOSS_WORKERS は Config.DecodeWorkers（0 ならデフォルト）。handle の入口に Tracer を付け、KAIDOKU_LOSS_DETAIL（step か full、デフォルト
// full）で記録する。受け取る側は待たずに読み続ける。カーネルのプログラムが動いた回数、受け取ったイベントの数、
// Lost のイベントで知らされた数を出す。KAIDOKU_LOSS_CPUPROFILE にパスを書くと、記録しているあいだの CPU の
// プロファイルをそこに書く（go tool pprof で、session の run の goroutine がどこに時間を使ったかを見る）。

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"strconv"
	"strings"
	"testing"
	"time"

	tracer "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func lossEnv(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func buildLossTarget(t *testing.T) string {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	src := filepath.Join(filepath.Dir(file), "..", "..", "..", "..", "experiments", "event-loss", "target")
	out := filepath.Join(t.TempDir(), "target")
	cmd := exec.Command("go", "build", "-gcflags=all=-N -l", "-o", out, ".")
	cmd.Dir = src
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=", "CGO_ENABLED=0")
	if o, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build target: %v\n%s", err, o)
	}
	return out
}

func TestEventLoss(t *testing.T) {
	requireEBPF(t)
	restore := enableBPFStats(t)
	defer restore()
	bin := buildLossTarget(t)
	goroutines := lossEnv("KAIDOKU_LOSS_GOROUTINES", "4")
	seconds := lossEnv("KAIDOKU_LOSS_SECONDS", "5")
	detail := domain.DetailLevel(lossEnv("KAIDOKU_LOSS_DETAIL", string(domain.DetailFull)))
	workers, _ := strconv.Atoi(lossEnv("KAIDOKU_LOSS_WORKERS", "0"))
	args := []string{goroutines, seconds}
	if rate := os.Getenv("KAIDOKU_LOSS_RATE"); rate != "" {
		args = append(args, rate)
	}
	cmd := exec.Command(bin, args...)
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
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	s, err := tracer.NewTracer(tracer.Config{DecodeWorkers: workers}).Attach(ctx, domain.Process{Component: "target", PID: cmd.Process.Pid, BinaryPath: bin})
	if err != nil {
		t.Fatal(err)
	}
	if err := contract.SetProbes(ctx, s, []domain.Probe{{ID: "handle", Component: "target", Function: "main.handle", Detail: detail}}); err != nil {
		t.Fatal(err)
	}
	if p := os.Getenv("KAIDOKU_LOSS_CPUPROFILE"); p != "" {
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := pprof.StartCPUProfile(f); err != nil {
			t.Fatal(err)
		}
		defer func() {
			pprof.StopCPUProfile()
			_ = f.Close()
		}()
	}
	var events, lost, bytes int
	done := make(chan struct{})
	go func() {
		defer close(done)
		for te := range s.Events() {
			if te.Lost != nil {
				lost += te.Lost.Count
				continue
			}
			events++
			for _, fv := range te.Event.Values {
				bytes += len(fv.Args) + len(fv.Locals)
			}
		}
	}()
	var calls string
	sc := bufio.NewScanner(stdout)
	for sc.Scan() {
		if c, ok := strings.CutPrefix(sc.Text(), "calls "); ok {
			calls = c
		}
	}
	runTime, runs := progStats(t)
	start := time.Now()
	if err := s.Detach(context.Background()); err != nil {
		t.Errorf("Detach: %v", err)
	}
	<-done
	drain := time.Since(start)
	n, _ := strconv.Atoi(calls)
	t.Logf("detail=%s goroutines=%s rate=%s workers=%d: calls %d, kernel runs %d (%.0f ns per run), events %d, lost %d, values %d, drained %v after the target stopped",
		detail, goroutines, os.Getenv("KAIDOKU_LOSS_RATE"), workers, n, runs, float64(runTime)/float64(max(runs, 1)), events, lost, bytes, drain)
}
