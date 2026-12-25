//go:build linux

package ebpf_test

import (
	"context"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/binfo"
	tracer "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/testtarget"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// farCalls は、testtarget の interruptedCalls が farArgument を呼ぶ回数。
const farCalls = 5000

// goroutine が中断されても、行と入口の観測は、1回の実行に1件だけ出る。arm64 の Go は、位置の大きい読み書きの途中で中断した
// goroutine を、その先頭の命令からやり直すので、先頭に付けると2件になる（binfo.OnceAddr）。amd64 にはやり直しの列がないので、
// 直しを確かめられるのは arm64 だけ。
//
//	sudo -E env "PATH=$PATH" KAIDOKU_BINFO_GO_VERSIONS=go1.24.13 go test -count=1 -v -run TestInterrupted ./internal/adapter/tracer/ebpf/
func TestInterruptedGoroutineIsObservedOnce(t *testing.T) {
	requireEBPF(t)
	for _, tc := range testtarget.Toolchains() {
		b := testtarget.Build{Toolchain: tc}
		t.Run(b.String(), func(t *testing.T) {
			requireRestartable(t, b)
			tg := startTarget(t, b)
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			s, err := tracer.NewTracer(tracer.Config{EventBuffer: 4 * farCalls}).Attach(ctx, tg.process)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Detach(context.Background()) })
			entry := domain.Probe{
				ID: "far-entry", Component: "target", Function: "main.farArgument", Detail: domain.DetailStep,
				Extract: []domain.Extraction{{Name: "n", Expr: "n"}},
			}
			line := entry
			line.ID, line.File, line.Line = "far-line", targetFile, testtarget.Line(t, "// probe:restart")
			if err := contract.SetProbes(ctx, s, []domain.Probe{entry, line}); err != nil {
				t.Fatal(err)
			}
			tg.send(t, "interrupted")
			if err := s.Detach(ctx); err != nil {
				t.Fatal(err)
			}
			seen := map[domain.ProbeID]map[string]int{entry.ID: {}, line.ID: {}}
			for te := range s.Events() {
				e := eventOf(t, te)
				seen[e.Probe][e.Extracted["n"]]++
			}
			for id, counts := range seen {
				twice := 0
				for i := range farCalls {
					switch counts[strconv.Itoa(i)] {
					case 0:
						t.Fatalf("%s: no event for the call %d", id, i)
					case 1:
					default:
						twice++
					}
				}
				if twice > 0 {
					t.Errorf("%s: %d of %d calls were observed more than once", id, twice, farCalls)
				}
			}
		})
	}
}

// requireRestartable は、このテストが観測する行が、arm64 でやり直しの列から始まることを確かめる（コンパイラが変わって列でなく
// なると、テストが何も確かめなくなるため）。
func requireRestartable(t *testing.T, b testtarget.Build) {
	t.Helper()
	bin, err := binfo.Open(testtarget.Binary(t, b))
	if err != nil {
		t.Fatal(err)
	}
	defer bin.Close()
	fs, err := bin.Funcs("main.farArgument")
	if err != nil {
		t.Fatal(err)
	}
	files := bin.SourceFiles("testdata/target/main.go")
	if len(files) != 1 {
		t.Fatalf("SourceFiles = %v, want one", files)
	}
	addr, err := bin.LineAddr(fs[0], files[0], testtarget.Line(t, "// probe:restart"))
	if err != nil {
		t.Fatal(err)
	}
	once, err := bin.OnceAddr(fs[0], addr)
	if err != nil {
		t.Fatal(err)
	}
	if moved := once != addr; moved != (runtime.GOARCH == "arm64") {
		t.Errorf("OnceAddr(%#x) = %#x on %s", addr, once, runtime.GOARCH)
	}
}
