// boxagent は、判断の記録 0006 の「箱ごとのエージェント」の実験用の最小の代役。
// 箱（コンテナ）の PID 1 として動き、コンポーネントを子として起動し、HTTP で次を受ける。
//
//	GET  /info            コンポーネントの PID とバイナリ
//	POST /run   {argv, stdin, timeout_s}  道具（probecheck、dlv、gcore など）をエージェントの子として動かす。argv の {pid} はコンポーネントの PID
//	POST /stop            コンポーネントに SIGSTOP を送り、止まった（状態 T）のを確かめた時刻を返す
//	POST /dump  {method}  止めたままコアダンプを取る（gcore か dlv の dump）
//	POST /cont            SIGCONT
//
// 実験用: 箱の内側のネットワークだけで待ち受け、X-Token ヘッダーをトークンのファイルと比べる。本物のエージェントの API ではない。
//
// 使い方: boxagent -name kcm -listen :7070 -token-file /run/secrets/agent-token -cores /cores -- <コマンド> <引数>...
package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type agent struct {
	name, cores, dlv string
	token            []byte
	cmd              *exec.Cmd
	mu               sync.Mutex
	stoppedAt        time.Time
}

func ns(t time.Time) int64 { return t.UnixNano() }

func procState(pid int) string {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return "?"
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	if i < 0 || i+2 >= len(s) {
		return "?"
	}
	return s[i+2 : i+3]
}

func (a *agent) pid() int { return a.cmd.Process.Pid }

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (a *agent) auth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Token")), a.token) != 1 {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		h(w, r)
	}
}

func trunc(b []byte) string {
	const max = 20000
	if len(b) > max {
		return string(b[:max]) + "\n...(truncated)"
	}
	return string(b)
}

func (a *agent) run(argv []string, stdin string, timeout time.Duration) map[string]any {
	for i := range argv {
		argv[i] = strings.ReplaceAll(argv[i], "{pid}", strconv.Itoa(a.pid()))
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := exec.CommandContext(ctx, argv[0], argv[1:]...)
	c.Stdin = strings.NewReader(stdin)
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	t0 := time.Now()
	err := c.Run()
	code := 0
	if err != nil {
		code = -1
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		}
	}
	return map[string]any{"argv": argv, "exit": code, "err": fmt.Sprint(err), "dur_s": time.Since(t0).Seconds(),
		"out": trunc(out.Bytes()), "target_state_after": procState(a.pid())}
}

func main() {
	name := flag.String("name", "box", "箱の名前")
	listen := flag.String("listen", ":7070", "待ち受けるアドレス")
	tokenFile := flag.String("token-file", "/run/secrets/agent-token", "トークンのファイル")
	cores := flag.String("cores", "/cores", "コアダンプを置く場所")
	dlv := flag.String("dlv", "/opt/kaidoku/bin/dlv", "dlv の場所")
	flag.Parse()
	tok, err := os.ReadFile(*tokenFile)
	if err != nil {
		log.Fatal(err)
	}
	a := &agent{name: *name, cores: *cores, dlv: *dlv, token: bytes.TrimSpace(tok)}
	a.cmd = exec.Command(flag.Arg(0), flag.Args()[1:]...)
	a.cmd.Stdout, a.cmd.Stderr = os.Stdout, os.Stderr
	if err := a.cmd.Start(); err != nil {
		log.Fatal(err)
	}
	log.Printf("boxagent %s: started %v pid %d", a.name, flag.Args(), a.pid())

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		s := <-sig
		_ = a.cmd.Process.Signal(syscall.SIGCONT)
		_ = a.cmd.Process.Signal(s)
		time.Sleep(3 * time.Second)
		os.Exit(0)
	}()
	go func() {
		err := a.cmd.Wait()
		log.Printf("boxagent %s: component exited: %v", a.name, err)
		os.Exit(1)
	}()

	http.HandleFunc("/info", a.auth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"name": a.name, "pid": a.pid(), "argv": a.cmd.Args, "state": procState(a.pid())})
	}))
	http.HandleFunc("/run", a.auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Argv     []string `json:"argv"`
			Stdin    string   `json:"stdin"`
			TimeoutS int      `json:"timeout_s"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Argv) == 0 {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if req.TimeoutS == 0 {
			req.TimeoutS = 60
		}
		writeJSON(w, a.run(req.Argv, req.Stdin, time.Duration(req.TimeoutS)*time.Second))
	}))
	http.HandleFunc("/stop", a.auth(func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		defer a.mu.Unlock()
		recv := time.Now()
		err := a.cmd.Process.Signal(syscall.SIGSTOP)
		sent := time.Now()
		confirmed := time.Time{}
		for i := 0; i < 2000; i++ {
			if procState(a.pid()) == "T" {
				confirmed = time.Now()
				break
			}
			time.Sleep(500 * time.Microsecond)
		}
		a.stoppedAt = sent
		writeJSON(w, map[string]any{"name": a.name, "err": fmt.Sprint(err), "recv_ns": ns(recv), "signal_ns": ns(sent),
			"confirmed_ns": ns(confirmed), "confirmed": !confirmed.IsZero()})
	}))
	http.HandleFunc("/dump", a.auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		var res map[string]any
		var core string
		switch req.Method {
		case "dlv":
			core = fmt.Sprintf("%s/%s.dlv.%d", a.cores, a.name, a.pid())
			res = a.run([]string{a.dlv, "attach", "{pid}", "--allow-non-terminal-interactive=true"},
				"dump "+core+"\nquit\nn\n", 300*time.Second)
		default:
			core = fmt.Sprintf("%s/%s.%d", a.cores, a.name, a.pid())
			res = a.run([]string{"gcore", "-o", a.cores + "/" + a.name, "{pid}"}, "", 300*time.Second)
		}
		if st, err := os.Stat(core); err == nil {
			if s, ok := st.Sys().(*syscall.Stat_t); ok {
				res["core_disk_mb"] = s.Blocks * 512 / 1_000_000
			}
			res["core"] = core
		}
		res["name"] = a.name
		res["end_ns"] = ns(time.Now())
		delete(res, "out")
		writeJSON(w, res)
	}))
	http.HandleFunc("/cont", a.auth(func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		defer a.mu.Unlock()
		err := a.cmd.Process.Signal(syscall.SIGCONT)
		t := time.Now()
		writeJSON(w, map[string]any{"name": a.name, "err": fmt.Sprint(err), "cont_ns": ns(t),
			"stopped_s": t.Sub(a.stoppedAt).Seconds()})
	}))
	log.Fatal(http.ListenAndServe(*listen, nil))
}
