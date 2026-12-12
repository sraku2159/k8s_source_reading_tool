// tracer は experiments/goroutine-corr/cmd/tracer を写したもの（#48 用に -proc を足した）。
// Delve の headless サーバーに JSON-RPC でつなぎ、設定ファイルに書いた場所に
// tracepoint を置いて、止まるたびに goroutine の情報と式の値を JSON Lines で書き出す。
//
// 使い方:
//
//	tracer -addr 127.0.0.1:2345 funcs '<正規表現>'      関数名を一覧する
//	tracer -addr 127.0.0.1:2345 -config tp.json -out events.jsonl trace
//
// trace は SIGINT か SIGTERM で止める。止めると tracepoint を消し、対象のプロセスを動かしたまま切り離す。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"reflect"
	"strings"
	"syscall"
	"time"

	"github.com/go-delve/delve/service/api"
	"github.com/go-delve/delve/service/rpc2"

	"kaidoku-dev/experiments/apiserver-etcd-corr/internal/event"
)

// Tracepoint は設定ファイルの1行で、tracepoint を1つ（Return が true なら関数の戻りの数だけ）置く。
type Tracepoint struct {
	// Name は記録に残す名前。
	Name string `json:"name"`
	// Loc は Delve の位置の式（関数名か「ファイル:行」）。
	Loc string `json:"loc"`
	// Vars は止まったときに評価する式。
	Vars []string `json:"vars,omitempty"`
	// Return が true なら、関数の入口ではなく戻りに置く。
	Return bool `json:"return,omitempty"`
}

func main() {
	addr := flag.String("addr", "127.0.0.1:2345", "Delve の headless サーバーのアドレス")
	config := flag.String("config", "", "tracepoint の設定ファイル（JSON の配列）")
	out := flag.String("out", "events.jsonl", "記録を書き出すファイル")
	proc := flag.String("proc", "", "記録に残すプロセスの名前（apiserver、etcd）")
	flag.Parse()

	switch flag.Arg(0) {
	case "funcs":
		client := rpc2.NewClient(*addr)
		fns, err := client.ListFunctions(flag.Arg(1), 0)
		if err != nil {
			log.Fatal(err)
		}
		for _, f := range fns {
			fmt.Println(f)
		}
	case "trace":
		if err := trace(*addr, *config, *out, *proc); err != nil {
			log.Fatal(err)
		}
	default:
		log.Fatalf("unknown command %q", flag.Arg(0))
	}
}

func loadConfig(path string) ([]Tracepoint, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var tps []Tracepoint
	if err := json.Unmarshal(b, &tps); err != nil {
		return nil, err
	}
	return tps, nil
}

func trace(addr, configPath, outPath, proc string) error {
	tps, err := loadConfig(configPath)
	if err != nil {
		return err
	}
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := json.NewEncoder(f)

	setup := time.Now()
	client := rpc2.NewClient(addr)
	// dlv attach --continue で動かしたままのときは、tracepoint を置く前に止める（動いているあいだは置けない）。
	if st, err := client.GetStateNonBlocking(); err == nil && st.Running {
		if _, err := client.Halt(); err != nil {
			return fmt.Errorf("halt: %w", err)
		}
	}
	var ids []int
	for _, tp := range tps {
		bps, err := create(client, tp)
		if err != nil {
			return fmt.Errorf("%s (%s): %w", tp.Name, tp.Loc, err)
		}
		for _, bp := range bps {
			// 0002 で、位置が「:0」と表示された tracepoint は一度も止まらなかった。置けなかったものとして止める。
			if bp.Line == 0 {
				return fmt.Errorf("%s (%s): resolved to line 0", tp.Name, tp.Loc)
			}
			ids = append(ids, bp.ID)
			log.Printf("tracepoint %s id=%d %s:%d", bp.Name, bp.ID, bp.File, bp.Line)
		}
	}
	log.Printf("ready tracepoints=%d setup=%s", len(ids), time.Since(setup))

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	stopping := make(chan struct{})
	go func() {
		<-sig
		close(stopping)
		if _, err := client.Halt(); err != nil {
			log.Printf("halt: %v", err)
		}
	}()

	var seq, stops int
	start := time.Now()
	for {
		ch := client.Continue()
		for state := range ch {
			now := time.Now()
			if state.Err != nil {
				log.Printf("continue: %v", state.Err)
			}
			if state.Exited {
				return fmt.Errorf("target exited")
			}
			stops++
			for _, th := range state.Threads {
				if th.Breakpoint == nil || !(th.Breakpoint.Tracepoint || th.Breakpoint.TraceReturn) {
					continue
				}
				seq++
				if err := enc.Encode(toEvent(proc, seq, stops, now, th)); err != nil {
					return err
				}
			}
		}
		// Continue のチャネルは tracepoint 以外で止まると閉じる。Halt で止めたときは抜ける。
		select {
		case <-stopping:
			log.Printf("events=%d stops=%d elapsed=%s", seq, stops, time.Since(start))
			for _, id := range ids {
				if _, err := client.ClearBreakpoint(id); err != nil {
					log.Printf("clear %d: %v", id, err)
				}
			}
			return client.Detach(false)
		default:
			log.Printf("stopped outside a tracepoint; continuing")
		}
	}
}

func create(client *rpc2.RPCClient, tp Tracepoint) ([]*api.Breakpoint, error) {
	base := api.Breakpoint{
		Name:       tp.Name,
		Tracepoint: true,
		Goroutine:  true,
		Variables:  tp.Vars,
	}
	if !tp.Return {
		bp, err := client.CreateBreakpointWithExpr(&base, tp.Loc, nil, false)
		if err != nil {
			return nil, err
		}
		return []*api.Breakpoint{bp}, nil
	}
	addrs, err := client.FunctionReturnLocations(tp.Loc)
	if err != nil {
		return nil, err
	}
	var bps []*api.Breakpoint
	for i, a := range addrs {
		b := base
		b.Name = fmt.Sprintf("%sRet%d", tp.Name, i)
		b.Tracepoint = false
		b.TraceReturn = true
		b.Addr = a
		bp, err := client.CreateBreakpoint(&b)
		if err != nil {
			return nil, err
		}
		bps = append(bps, bp)
	}
	return bps, nil
}

func toEvent(proc string, seq, stop int, now time.Time, th *api.Thread) event.Event {
	name := th.Breakpoint.Name
	if th.Breakpoint.TraceReturn {
		if i := strings.LastIndex(name, "Ret"); i > 0 {
			name = name[:i]
		}
	}
	ev := event.Event{
		Proc:   proc,
		Seq:    seq,
		Stop:   stop,
		Time:   now,
		Point:  name,
		Return: th.Breakpoint.TraceReturn,
		GID:    th.GoroutineID,
		Vars:   map[string]string{},
	}
	if info := th.BreakpointInfo; info != nil {
		if g := info.Goroutine; g != nil {
			ev.GoStatement = fmt.Sprintf("%s:%d", g.GoStatementLoc.File, g.GoStatementLoc.Line)
			if g.StartLoc.Function != nil {
				ev.StartFunc = g.StartLoc.Function.Name()
			}
		}
		// 式の結果の Name は、型アサーションを含む式では式と違う名前になる（例: data.Header.Revision）。
		// 設定に書いた式を名前に使う（Variables は設定の式と同じ順に並ぶ）。
		for i, v := range info.Variables {
			name := v.Name
			if i < len(th.Breakpoint.Variables) {
				name = th.Breakpoint.Variables[i]
			}
			ev.Vars[name] = value(v)
		}
	}
	return ev
}

func value(v api.Variable) string {
	if v.Unreadable != "" {
		return "unreadable: " + v.Unreadable
	}
	// 文字列は引用符を付けずに値をそのまま返す（SinglelineString は空の文字列を `""` と表示する）。
	if v.Kind == reflect.String || (v.Value != "" && len(v.Children) == 0) {
		return v.Value
	}
	return v.SinglelineString()
}
