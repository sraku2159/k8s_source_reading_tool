// Command target は forksnap のテストがスナップショットを取る小さなプログラム。main の goroutine が handle を 5ms ごとに呼び、
// 別の goroutine が ticks を 1ms ごとに増やし続ける（スナップショットを取っているあいだ、ほかのスレッドが止まらないことを確かめる）。
// SIGUSR1 を受け取るたびに usr1 を増やす（スナップショットのあいだに届いたシグナルが、あとで届くことを確かめる）。
// 環境変数 LISTEN があれば、空いているポートで待ち受け、そのアドレスを LISTEN のファイルに書く（終わったあとに、同じポートをもう一度使えることを確かめる）。
// 環境変数 THREADS があれば、スレッドを作っては終わらせ続ける（スレッドが増えるあいだに付けたり外したりできることを確かめる）。
package main

import (
	"fmt"
	"net"
	"os"
	"os/signal"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
)

type payload struct {
	N    int64
	Name string
	Next *payload
}

var (
	// last は handle を呼ぶ直前に、渡す payload の N を入れる（スナップショットのメモリとレジスタが同じ瞬間か確かめる）。
	last  atomic.Int64
	ticks atomic.Int64
	usr1  atomic.Int64
)

// handle はスナップショットを取る関数。入口のスタックの確かめがあるよう、呼び出しを含める。
//
//go:noinline
func handle(p *payload) int64 { return sum(p) + 1 }

//go:noinline
func sum(p *payload) int64 {
	var s int64
	for q := p; q != nil; q = q.Next {
		s += q.N
	}
	return s
}

// allowAnyTracer は、Yama の ptrace_scope が 1 のマシンでも、祖先でないプロセス（テストが起動するヘルパー）が
// アタッチできるようにする（PR_SET_PTRACER_ANY）。本番の Box では CAP_SYS_PTRACE でアタッチするので要らない。Yama が
// なければ EINVAL になるが、そのときは何もしなくてよい。
func allowAnyTracer() {
	const prSetPtracer, prSetPtracerAny = 0x59616d61, ^uintptr(0)
	syscall.RawSyscall(syscall.SYS_PRCTL, prSetPtracer, prSetPtracerAny, 0)
}

// churnThreads は、スレッドに固定した goroutine を終わらせ続ける。Go のランタイムは、そのたびにスレッドを終わらせ、新しく作る。
func churnThreads() {
	for {
		done := make(chan struct{})
		go func() {
			runtime.LockOSThread()
			close(done)
		}()
		<-done
	}
}

func main() {
	go func() {
		for {
			ticks.Add(1)
			time.Sleep(time.Millisecond)
		}
	}()
	received := make(chan os.Signal, 1)
	signal.Notify(received, syscall.SIGUSR1)
	go func() {
		for range received {
			usr1.Add(1)
		}
	}()
	if file := os.Getenv("LISTEN"); file != "" {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err == nil {
			err = os.WriteFile(file, []byte(l.Addr().String()), 0o600)
		}
		if err != nil {
			fmt.Println("listen:", err)
			os.Exit(1)
		}
	}
	if os.Getenv("THREADS") != "" {
		go churnThreads()
	}
	allowAnyTracer()
	fmt.Println("ready")
	os.Stdout.Sync()
	for n := int64(1); ; n++ {
		p := &payload{N: n, Name: fmt.Sprint("p", n), Next: &payload{N: -n}}
		last.Store(n)
		handle(p)
		time.Sleep(5 * time.Millisecond)
	}
}
