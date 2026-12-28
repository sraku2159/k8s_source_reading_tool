//go:build linux

package process_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// sharedReasons は testdata/reasons.json。画面は、失敗の理由と止め終えられない理由の文から説明を選ぶ
// （ui/src/pages/overview の failureReason.ts と unfinishedStops.ts）。画面のテストも同じファイルを読むので、ここで本物のプロセスから
// 出た文と比べておけば、文を変えたときに、画面の説明が合わなくなることに気づける。
type sharedReasons struct {
	Failures        []sharedReason `json:"failures"`
	UnfinishedStops []sharedReason `json:"unfinishedStops"`
}

type sharedReason struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

func readSharedReasons(t *testing.T) sharedReasons {
	t.Helper()
	data, err := os.ReadFile("testdata/reasons.json")
	must(t, err, "read the shared reasons")
	var out sharedReasons
	must(t, json.Unmarshal(data, &out), "parse the shared reasons")
	return out
}

// checkReasons は、list の行ごとに、同じ名前の produce が本物のプロセスから得た文が、行の文と同じかを確かめる。
func checkReasons(t *testing.T, list []sharedReason, produce map[string]func(t *testing.T) string) {
	t.Helper()
	if len(list) != len(produce) {
		t.Errorf("reasons.json has %d reasons, want the %d produced here", len(list), len(produce))
	}
	for _, r := range list {
		t.Run(r.Name, func(t *testing.T) {
			f, ok := produce[r.Name]
			if !ok {
				t.Fatal("no process produces this reason")
			}
			if got := f(t); got != r.Reason {
				t.Errorf("reason = %q, want %q (change reasons.json and the text on the screen together)", got, r.Reason)
			}
		})
	}
}

func TestFailureReasonsMatchTheScreen(t *testing.T) {
	// failure は、def のコンポーネントを ctx で起動し、起動したら then を呼び、最後に流れた失敗の理由を返す。
	failure := func(t *testing.T, ctx context.Context, cfg process.Config, def domain.ComponentDefinition, prepare func(*process.Runtime), then func(domain.Process)) string {
		t.Helper()
		r := newRuntime(t, cfg, def)
		must(t, r.Build(testContext(t), good, plan(good, goodSource(t)), domain.Settings{}), "Build")
		if prepare != nil {
			prepare(r)
		}
		changes, err := r.States(testContext(t))
		must(t, err, "States")
		p, err := r.Start(ctx, good)
		if then != nil {
			must(t, err, "Start")
			then(p)
		} else if err == nil {
			t.Fatal("Start succeeded, want a failure")
		}
		var reason string
		waitChange(t, changes, func(c domain.StateChange) bool {
			reason = c.Reason
			// 自分で終わった変化のあとに、起動の失敗が続く。起動できたものには続かない。
			return c.State == domain.StateFailed && (then != nil || c.Exit == nil)
		})
		return reason
	}
	silent := func(t *testing.T) domain.ComponentDefinition {
		def := definition(t, good)
		def.ReadyURL = "http://127.0.0.1:" + strconv.Itoa(freePort(t)) + "/ready"
		return def
	}
	send := func(t *testing.T, sig syscall.Signal) func(domain.Process) {
		return func(p domain.Process) { must(t, syscall.Kill(p.PID, sig), "signal the process") }
	}
	checkReasons(t, readSharedReasons(t).Failures, map[string]func(t *testing.T) string{
		"exits before it is ready": func(t *testing.T) string {
			def := definition(t, good)
			def.Args = []string{"--listen=not-an-address"}
			return failure(t, testContext(t), process.Config{}, def, nil, nil)
		},
		"is not ready in time": func(t *testing.T) string {
			return failure(t, testContext(t), process.Config{ReadyTimeout: time.Second}, silent(t), nil, nil)
		},
		"the start is canceled": func(t *testing.T) string {
			ctx, cancel := context.WithCancel(testContext(t))
			time.AfterFunc(200*time.Millisecond, cancel)
			return failure(t, ctx, process.Config{}, silent(t), nil, nil)
		},
		"is killed by a signal": func(t *testing.T) string {
			return failure(t, testContext(t), process.Config{}, definition(t, good), nil, send(t, syscall.SIGKILL))
		},
		"exits with a code": func(t *testing.T) string {
			return failure(t, testContext(t), process.Config{}, definition(t, good), nil, send(t, syscall.SIGUSR1))
		},
		"cannot be executed": func(t *testing.T) string {
			dir, binary := t.TempDir(), ""
			reason := failure(t, testContext(t), process.Config{Dir: dir}, definition(t, good), func(*process.Runtime) {
				copies, err := filepath.Glob(filepath.Join(dir, string(good), "builds", "build-*", "*"))
				if err != nil || len(copies) != 1 {
					t.Fatalf("copies of the build = %v, %v, want one", copies, err)
				}
				binary = copies[0]
				must(t, os.Chmod(binary, 0o600), "make the binary unexecutable")
			}, nil)
			return strings.ReplaceAll(reason, binary, "/builds/component")
		},
	})
}

func TestUnfinishedStopReasonsMatchTheScreen(t *testing.T) {
	checkReasons(t, readSharedReasons(t).UnfinishedStops, map[string]func(t *testing.T) string{
		"traced by a debugger": func(t *testing.T) string {
			ctx := testContext(t)
			r := newRuntime(t, process.Config{StopTimeout: 100 * time.Millisecond, KillTimeout: 100 * time.Millisecond}, definition(t, good))
			must(t, r.Build(ctx, good, plan(good, goodSource(t)), domain.Settings{}), "Build")
			p, err := r.Start(ctx, good)
			must(t, err, "Start")
			tracer := attachTracer(t, p.PID)
			comm, err := os.ReadFile("/proc/" + strconv.Itoa(tracer.Process.Pid) + "/comm")
			must(t, err, "name of the tracer")
			changes, err := r.States(ctx)
			must(t, err, "States")
			if err := r.Stop(ctx, good); err == nil {
				t.Fatal("Stop of a traced process succeeded")
			}
			var reason string
			waitChange(t, changes, func(c domain.StateChange) bool {
				reason = c.Reason
				return c.State == domain.StateShuttingDown && c.Reason != ""
			})
			return strings.NewReplacer(
				"process "+strconv.Itoa(p.PID)+" ", "process 101 ",
				"process "+strconv.Itoa(tracer.Process.Pid)+" ", "process 202 ",
				"("+strings.TrimSpace(string(comm))+")", "(dlv)",
			).Replace(reason)
		},
		// カーネルの中で止まったプロセスは用意できないので、アタッチしているものがないプロセスで、文だけを作る。
		"not traced": func(*testing.T) string {
			self := os.Getpid()
			return strings.Replace(process.UnfinishedError(self).Error(), "process "+strconv.Itoa(self)+" ", "process 101 ", 1)
		},
	})
}
