//go:build experiment && linux

package ebpf_test

// 実験のための記録の道具（実験 0013、Issue #97）。ふだんのテストではビルドしない（-tags experiment のときだけ）。
// 動いているコンポーネントのプロセスに eBPF の Tracer を付け、組み込みの観測箇所をそのまま置いて、イベントを
// JSON Lines で書き出す。
//
//	KAIDOKU_EXP_TARGETS='etcd=<pid>=<バイナリ>=<ソース>;kube-apiserver=...' \
//	KAIDOKU_EXP_OUT=events.jsonl KAIDOKU_EXP_DUR=60s \
//	go test -tags experiment -run TestRecordBuiltinProbes -count=1 -timeout 0 ./internal/adapter/tracer/ebpf/
//
// ソースは、バイナリをビルドした参照先のソースの git の作業ツリー（絶対パス）。組み込みの行の定義の行は、その HEAD の
// コミットのファイルから探す（#783）。
// 取り付けて観測箇所を置き終えると、KAIDOKU_EXP_OUT に .ready を足したファイルを作る（送信を始める合図）。

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/builtin"
	gitbrowser "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// recorded は書き出すイベント（値の一覧とスタックは書かない）。
type recorded struct {
	Probe     domain.ProbeID       `json:"probe,omitempty"`
	Component domain.ComponentName `json:"component"`
	Goroutine domain.GoroutineID   `json:"goroutine,omitempty"`
	Time      int64                `json:"time"` // UnixNano
	Extracted map[string]string    `json:"extracted,omitempty"`
	Lost      int                  `json:"lost,omitempty"`
}

// recordedOf は、追跡が流したものを書き出す形にする。捨てた数の知らせは Lost だけを持つ。
func recordedOf(te domain.TracerEvent) recorded {
	if l := te.Lost; l != nil {
		return recorded{Component: l.Component, Time: l.Time.UnixNano(), Lost: l.Count}
	}
	ev := te.Event
	return recorded{Probe: ev.Probe, Component: ev.Component, Goroutine: ev.Goroutine, Time: ev.Time.UnixNano(), Extracted: ev.Extracted}
}

func TestRecordBuiltinProbes(t *testing.T) {
	spec, out := os.Getenv("KAIDOKU_EXP_TARGETS"), os.Getenv("KAIDOKU_EXP_OUT")
	if spec == "" || out == "" {
		t.Skip("KAIDOKU_EXP_TARGETS and KAIDOKU_EXP_OUT are not set")
	}
	dur, err := time.ParseDuration(os.Getenv("KAIDOKU_EXP_DUR"))
	if err != nil {
		t.Fatalf("KAIDOKU_EXP_DUR: %v", err)
	}
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var mu sync.Mutex
	enc := json.NewEncoder(f)
	ctx := context.Background()
	var wg sync.WaitGroup
	var sessions []func()
	counts := map[string]int{}
	for _, target := range strings.Split(spec, ";") {
		parts := strings.Split(target, "=")
		if len(parts) != 4 {
			t.Fatalf("bad target %q: want component=pid=binary=source", target)
		}
		comp := domain.ComponentName(parts[0])
		pid, err := strconv.Atoi(parts[1])
		if err != nil {
			t.Fatalf("bad pid in %q: %v", target, err)
		}
		probes, err := builtinProbes(ctx, comp, parts[3])
		if err != nil {
			t.Fatal(err)
		}
		s, err := ebpf.NewTracer(ebpf.Config{}).Attach(ctx, domain.Process{Component: comp, PID: pid, BinaryPath: parts[2]})
		if err != nil {
			t.Fatalf("attach %s: %v", comp, err)
		}
		// まとめて置けなければ1つずつ置き、置けないものを記録に残す（定義を直す手がかり）。
		if err := s.SetProbes(ctx, probes); err != nil {
			t.Logf("%s: SetProbes: %v", comp, err)
			var ok []domain.Probe
			for _, p := range probes {
				if err := s.SetProbes(ctx, []domain.Probe{p}); err != nil {
					t.Logf("%s: cannot place %s: %v", comp, p.ID, err)
					continue
				}
				ok = append(ok, p)
			}
			if err := s.SetProbes(ctx, ok); err != nil {
				t.Fatal(err)
			}
			probes = ok
		}
		for _, p := range probes {
			t.Logf("%s: placed %s", comp, p.ID)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			for te := range s.Events() {
				r := recordedOf(te)
				mu.Lock()
				if err := enc.Encode(r); err != nil {
					t.Error(err)
				}
				counts[string(comp)+"/"+string(r.Probe)]++
				mu.Unlock()
			}
		}()
		sessions = append(sessions, func() {
			if err := s.Detach(ctx); err != nil {
				t.Errorf("detach %s: %v", comp, err)
			}
		})
	}
	if err := os.WriteFile(out+".ready", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(dur)
	for _, detach := range sessions {
		detach()
	}
	wg.Wait()
	for k, n := range counts {
		t.Logf("%s: %d events", k, n)
	}
}

// builtinProbes は、作業ツリー dir の HEAD のコミットのソースから、component の組み込みの定義を引く。
func builtinProbes(ctx context.Context, component domain.ComponentName, dir string) ([]domain.Probe, error) {
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		return nil, fmt.Errorf("read the commit of %s: %w", dir, err)
	}
	files, err := gitbrowser.New(dir)
	if err != nil {
		return nil, err
	}
	c, err := builtin.New(files)
	if err != nil {
		return nil, err
	}
	return c.ProbesFor(ctx, component, domain.ResolvedSource{Commit: strings.TrimSpace(string(out)), WorkTree: dir})
}
