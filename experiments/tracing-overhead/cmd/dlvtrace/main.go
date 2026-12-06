// dlvtrace は案A（Delve の tracepoint）の追跡。プロセスごとに動かした Delve の headless サーバーに
// JSON-RPC でつなぎ、funcs/<数>/<プロセス>.json の位置に tracepoint を置いて、止まるたびに
// 集めた情報を記録に書く。Issue #3 の experiments/goroutine-corr/cmd/tracer をもとにした。
//
//	sudo dlvtrace -mode shallow -funcs funcs/10 -target kube-apiserver=127.0.0.1:2345 -target ... \
//	     -out <dir> -label-file <file>
//
// 入口には Tracepoint、ret の命令には TraceReturn のブレークポイントを、sites で求めた
// 同じアドレスに置く（案C と同じ位置）。
//
// SIGUSR1 を受けると、-label-file に書かれたラベルで、その時点の命中回数を
// <dir>/snapshots.tsv に書く。SIGINT か SIGTERM で tracepoint を消し、プロセスを動かしたまま切り離す。
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/go-delve/delve/service/api"
	"github.com/go-delve/delve/service/rpc2"

	"kaidoku-dev/experiments/tracing-overhead/internal/sites"
)

type targets []string

func (t *targets) String() string     { return strings.Join(*t, ",") }
func (t *targets) Set(v string) error { *t = append(*t, v); return nil }

// loadConfigs は、モードごとに tracepoint で読む値の設定。
//
//   - shallow: 引数だけ。ポインタをたどらない。dlv trace の -v 0 と同じ LoadConfig
//     （cmd/dlv/cmds/commands.go の getLoadConfigForVerbosity）。
//   - deep: 引数とローカル変数、ポインタの先まで、スタックを20フレーム。dlv trace の -v 4 と
//     --stack 20 と同じ。
func breakpointTemplate(mode string) (api.Breakpoint, error) {
	switch mode {
	case "shallow":
		cfg := api.LoadConfig{MaxStringLen: 64, MaxStructFields: 3}
		return api.Breakpoint{Goroutine: true, LoadArgs: &cfg}, nil
	case "deep":
		cfg := api.LoadConfig{FollowPointers: true, MaxVariableRecurse: 3, MaxStringLen: 256, MaxArrayValues: 100, MaxStructFields: -1}
		return api.Breakpoint{Goroutine: true, Stacktrace: 20, LoadArgs: &cfg, LoadLocals: &cfg}, nil
	}
	return api.Breakpoint{}, fmt.Errorf("unknown mode %q", mode)
}

type tracer struct {
	name   string
	addr   string
	client *rpc2.RPCClient
	set    sites.Set
	ids    []int
	// funcOf は、ブレークポイントの名前から関数の名前を引く。
	funcOf map[string]string
	hits   atomic.Uint64
	// halted は、SIGINT で止めるときに Halt を送ったことを示す。
	halted atomic.Bool
	// done は、追跡のループが抜けたことを示す。
	done atomic.Bool
}

func main() {
	mode := flag.String("mode", "shallow", "shallow か deep")
	funcsDir := flag.String("funcs", "", "funcs/<数> のディレクトリ")
	out := flag.String("out", ".", "記録を書くディレクトリ")
	labelFile := flag.String("label-file", "", "SIGUSR1 のときに読むラベルのファイル")
	validate := flag.String("validate", `\.syncDeployment$`, "値を validate.jsonl に書く関数（正規表現）")
	var tgs targets
	flag.Var(&tgs, "target", "<プロセスの名前>=<Delve のアドレス>（繰り返し指定する）")
	flag.Parse()
	if err := run(*mode, *funcsDir, *out, *labelFile, *validate, tgs); err != nil {
		log.Fatal(err)
	}
}

func run(mode, funcsDir, out, labelFile, validate string, tgs targets) error {
	tmpl, err := breakpointTemplate(mode)
	if err != nil {
		return err
	}
	valRe, err := regexp.Compile(validate)
	if err != nil {
		return err
	}
	evf, err := os.Create(filepath.Join(out, "events.jsonl"))
	if err != nil {
		return err
	}
	defer evf.Close()
	valf, err := os.Create(filepath.Join(out, "validate.jsonl"))
	if err != nil {
		return err
	}
	defer valf.Close()
	var wmu sync.Mutex
	ew := bufio.NewWriterSize(evf, 1<<20)
	vw := bufio.NewWriter(valf)
	defer func() {
		wmu.Lock()
		ew.Flush()
		vw.Flush()
		wmu.Unlock()
	}()
	enc := json.NewEncoder(ew)
	venc := json.NewEncoder(vw)

	var trs []*tracer
	for _, tg := range tgs {
		name, addr, ok := strings.Cut(tg, "=")
		if !ok {
			return fmt.Errorf("bad -target %q", tg)
		}
		b, err := os.ReadFile(filepath.Join(funcsDir, name+".json"))
		if err != nil {
			return err
		}
		t := &tracer{name: name, addr: addr, funcOf: map[string]string{}}
		if err := json.Unmarshal(b, &t.set); err != nil {
			return err
		}
		trs = append(trs, t)
	}

	// tracepoint を置く。Delve は取り付けたあとプロセスを止めたままにしているので、
	// 置き終えてから continue する。
	setup := time.Now()
	for _, t := range trs {
		start := time.Now()
		t.client = rpc2.NewClient(t.addr)
		mismatch, err := t.create(tmpl)
		if err != nil {
			return fmt.Errorf("%s: %w", t.name, err)
		}
		log.Printf("%s: breakpoints=%d probe-mismatch-with-delve=%d setup=%s", t.name, len(t.ids), mismatch, time.Since(start))
	}
	log.Printf("ready mode=%s setup=%s", mode, time.Since(setup))

	snapf, err := os.Create(filepath.Join(out, "snapshots.tsv"))
	if err != nil {
		return err
	}
	defer snapf.Close()
	snapshot := func(label string) {
		now := time.Now().UTC().Format(time.RFC3339Nano)
		var total uint64
		for _, t := range trs {
			n := t.hits.Load()
			total += n
			fmt.Fprintf(snapf, "%s\t%s\t%s\thits\t%d\n", label, now, t.name, n)
		}
		fmt.Fprintf(snapf, "%s\t%s\tall\thits\t%d\n", label, now, total)
		snapf.Sync()
	}

	var wg sync.WaitGroup
	errs := make(chan error, len(trs))
	for _, t := range trs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer t.done.Store(true)
			if err := t.loop(func(ev event) {
				wmu.Lock()
				defer wmu.Unlock()
				enc.Encode(ev)
				if valRe.MatchString(ev.Func) {
					venc.Encode(ev.validation())
				}
			}); err != nil {
				errs <- fmt.Errorf("%s: %w", t.name, err)
			}
		}()
	}

	sig := make(chan os.Signal, 4)
	signal.Notify(sig, syscall.SIGUSR1, syscall.SIGINT, syscall.SIGTERM)
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
wait:
	for {
		select {
		case s := <-sig:
			if s == syscall.SIGUSR1 {
				label := "unlabeled"
				if b, err := os.ReadFile(labelFile); err == nil {
					label = strings.TrimSpace(string(b))
				}
				snapshot(label)
				continue
			}
			break wait
		case err := <-errs:
			// 対象のプロセスが終わった（リースを失ったときなど）。ほかの対象の追跡は続ける。
			log.Printf("tracer stopped: %v", err)
		case <-done:
			break wait
		}
	}
	snapshot("stop")
	// 止める。Delve v1.27.2 では、TraceReturn のブレークポイントにいるスレッドがあるときに halt を送ると、
	// debugger.go#L1279 で BreakpointInfo が nil のまま参照されて halt の応答がエラーになる
	// （止める要求そのものは先に出ている）。また、止まった状態のスレッドがすべて tracepoint にいると、
	// rpc2 のクライアントは continue を送り直す（client.go#L138-L149）。そのため、追跡の
	// ループが抜けるまで halt を繰り返す。
	for _, t := range trs {
		t.halted.Store(true)
	}
	var hw sync.WaitGroup
	for _, t := range trs {
		hw.Add(1)
		go func() {
			defer hw.Done()
			deadline := time.Now().Add(2 * time.Minute)
			logged := false
			for !t.done.Load() && time.Now().Before(deadline) {
				if _, err := t.client.Halt(); err != nil && !logged {
					log.Printf("%s: halt: %s", t.name, firstLine(err.Error()))
					logged = true
				}
				time.Sleep(500 * time.Millisecond)
			}
			if !t.done.Load() {
				log.Printf("%s: tracer loop did not stop", t.name)
			}
		}()
	}
	hw.Wait()
	for _, t := range trs {
		if !t.done.Load() {
			continue
		}
		for _, id := range t.ids {
			if _, err := t.client.ClearBreakpoint(id); err != nil {
				log.Printf("%s: clear %d: %v", t.name, id, err)
			}
		}
		if err := t.client.Detach(false); err != nil {
			log.Printf("%s: detach: %v", t.name, err)
		}
		log.Printf("%s: stopped hits=%d", t.name, t.hits.Load())
	}
	return nil
}

// create は、入口に Tracepoint、ret の命令に TraceReturn のブレークポイントを置く。
// Delve が関数の名前から選ぶ入口の位置と、sites で求めた位置が違う関数の数を返す。
func (t *tracer) create(tmpl api.Breakpoint) (int, error) {
	mismatch := 0
	for i, fn := range t.set.Funcs {
		locs, _, err := t.client.FindLocation(api.EvalScope{GoroutineID: -1}, fn.Name, true, nil)
		if err != nil || len(locs) != 1 || locs[0].PC != fn.Probe {
			mismatch++
			got := "error"
			if err == nil && len(locs) > 0 {
				got = fmt.Sprintf("%#x (%d locations)", locs[0].PC, len(locs))
			}
			log.Printf("%s: %s: delve %s, sites %#x (%v)", t.name, fn.Name, got, fn.Probe, err)
		}
		bp := tmpl
		bp.Name = fmt.Sprintf("f%d", i)
		bp.Addr = fn.Probe
		bp.Tracepoint = true
		created, err := t.client.CreateBreakpoint(&bp)
		if err != nil {
			return mismatch, fmt.Errorf("%s entry %#x: %w", fn.Name, fn.Probe, err)
		}
		t.ids = append(t.ids, created.ID)
		t.funcOf[bp.Name] = fn.Name
		for j, ret := range fn.Rets {
			rb := tmpl
			rb.Name = fmt.Sprintf("f%dr%d", i, j)
			rb.Addr = ret
			rb.TraceReturn = true
			created, err := t.client.CreateBreakpoint(&rb)
			if err != nil {
				return mismatch, fmt.Errorf("%s ret %#x: %w", fn.Name, ret, err)
			}
			t.ids = append(t.ids, created.ID)
			t.funcOf[rb.Name] = fn.Name
		}
	}
	return mismatch, nil
}

// event は、tracepoint で止まったスレッド1つの記録。
type event struct {
	Time   time.Time           `json:"time"`
	Proc   string              `json:"proc"`
	Func   string              `json:"func"`
	Return bool                `json:"return"`
	Goid   int64               `json:"goid"`
	Tid    int                 `json:"tid"`
	Info   *api.BreakpointInfo `json:"info,omitempty"`
}

func (t *tracer) loop(emit func(event)) error {
	for {
		for state := range t.client.Continue() {
			now := time.Now()
			if state.Exited {
				return fmt.Errorf("target exited")
			}
			if state.Err != nil && !t.halted.Load() {
				return state.Err
			}
			for _, th := range state.Threads {
				if th.Breakpoint == nil || !(th.Breakpoint.Tracepoint || th.Breakpoint.TraceReturn) {
					continue
				}
				t.hits.Add(1)
				emit(event{
					Time:   now,
					Proc:   t.name,
					Func:   t.funcOf[th.Breakpoint.Name],
					Return: th.Breakpoint.TraceReturn,
					Goid:   th.GoroutineID,
					Tid:    th.ID,
					Info:   th.BreakpointInfo,
				})
			}
		}
		// Continue のチャネルは tracepoint 以外で止まると閉じる。Halt で止めたときは抜ける。
		if t.halted.Load() {
			return nil
		}
		log.Printf("%s: stopped outside a tracepoint; continuing", t.name)
	}
}

// Validation は、値を読めているかを確かめるための記録。案C の ebpftrace の validate.jsonl と同じ形。
type Validation struct {
	Proc   string   `json:"proc"`
	Func   string   `json:"func"`
	Return bool     `json:"return"`
	Goid   int64    `json:"goid"`
	Tid    int      `json:"tid"`
	Key    string   `json:"key,omitempty"`
	Stack  []string `json:"stack,omitempty"`
	Errors []string `json:"errors,omitempty"`
}

func (ev event) validation() Validation {
	v := Validation{Proc: ev.Proc, Func: ev.Func, Return: ev.Return, Goid: ev.Goid, Tid: ev.Tid}
	if ev.Info == nil || ev.Return {
		return v
	}
	for _, a := range ev.Info.Arguments {
		if a.Name == "key" {
			v.Key = a.Value
		}
	}
	for _, f := range ev.Info.Stacktrace {
		if f.Function != nil {
			v.Stack = append(v.Stack, f.Function.Name())
		} else {
			v.Stack = append(v.Stack, fmt.Sprintf("%#x", f.PC))
		}
	}
	return v
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}
