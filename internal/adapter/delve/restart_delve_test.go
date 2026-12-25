//go:build delve_v1_26 || delve_v1_27 || delve_old

package delve_test

import (
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// farCalls は、testdata/target の interrupted が far を呼ぶ回数。
const farCalls = 300

// goroutine が中断されても、関数の名前と行のブレークポイントでは、1回の呼び出しに1回ずつ止まる。arm64 の Go は、位置の大きい読み書きの
// 途中で中断した goroutine を、その先頭の命令からやり直す。先頭に置くと、続きを実行した直後の中断で、同じ呼び出しでもう一度止まる
// （binfo.OnceAddr）。amd64 にはやり直しの列がないので、直しを確かめられるのは arm64 だけ。
func TestInterruptedGoroutineStopsOnce(t *testing.T) {
	line := domain.Location{File: targetFile, Line: markedLine(t, "// far:line")}
	requireRestartable(t, line)
	for _, tc := range []struct {
		name string
		loc  domain.Location
	}{
		{"function", domain.Location{Function: "main.far"}},
		{"line", line},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tg := startTarget(t)
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			s, err := newDebugger(t, t.TempDir()).Attach(ctx, tg.process)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Detach(context.WithoutCancel(ctx))
			if _, err := s.SetBreakpoint(ctx, tc.loc); err != nil {
				t.Fatal(err)
			}
			tg.write(t, "interrupted")
			stops := 0
			for running := true; running; {
				select {
				case <-s.Stopped():
					stops++
					if err := s.Continue(ctx); err != nil {
						t.Fatal(err)
					}
				case <-tg.lines:
					running = false
				case <-ctx.Done():
					t.Fatalf("the target did not finish after %d stops", stops)
				}
			}
			if stops != farCalls {
				t.Errorf("stopped %d times in %d calls, want once in each", stops, farCalls)
			}
		})
	}
}

// requireRestartable は、far の行 loc が、arm64 でやり直しの列から始まることを確かめる（コンパイラが変わって列でなくなると、
// テストが何も確かめなくなるため）。シグナルで中断しない Go 1.13 以前では確かめない。
func requireRestartable(t *testing.T, loc domain.Location) {
	t.Helper()
	if minor, err := delve.GoMinor(testGoToolchain); err != nil {
		t.Fatal(err)
	} else if minor < 14 {
		return
	}
	bin, err := binfo.Open(targetBinary(t))
	if err != nil {
		t.Fatal(err)
	}
	defer bin.Close()
	fs, err := bin.Funcs("main.far")
	if err != nil {
		t.Fatal(err)
	}
	files := bin.SourceFiles("testdata/target/main.go")
	if len(files) != 1 {
		t.Fatalf("SourceFiles = %v, want one", files)
	}
	addr, err := bin.LineAddr(fs[0], files[0], loc.Line)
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
