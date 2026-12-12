// bench は、スタックのすべてのフレームの値を読めるかを確かめるための小さなプログラム（実験 #123）。
// どのフレームの値も、seq と深さから決まる式で作るので、読んだ値が正しいかを式で確かめられる（verify.py）。
//
//	bench check <回数> <深さ> [grow]  leaf を 5 ミリ秒ごとに、毎回新しい goroutine の深さ+5 段の底で呼ぶ。
//	                                 grow を付けると、先に goroutine のスタックを伸ばしておき、途中でスタックが移らないようにする
//	bench cost <秒数> <深さ>    leaf を繰り返し呼び、1秒ごとに1回あたりの時間（ナノ秒）を出す
package main

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

type item struct {
	Name string
	Gen  int
}

type walker struct {
	id    int
	label string
}

var sink int

// leaf に uprobe を付ける。
//
//go:noinline
func leaf(seq, depth int) int { return seq + depth }

func (w *walker) step(seq int, msg string) int {
	cnt := seq * 3
	r := gen(seq, cnt)
	later := cnt + 1 // 呼び出しより後で宣言する（読む側は宣言の前として隠す）
	return r + later + len(msg) + w.id
}

func gen[T any](seq int, v T) int {
	arr := [3]int{seq, seq + 1, seq + 2}
	f := func(k int) int {
		inner := k * 2
		return leaf(seq, inner)
	}
	return f(arr[1])
}

func chain(seq, depth int, tag string, it *item) int {
	local := seq*1000 + depth
	name := "chain-" + strconv.Itoa(seq) + "-" + strconv.Itoa(depth)
	half := float64(local) / 4
	even := depth%2 == 0
	var ia any = it
	sl := []int{seq, depth, local}
	var r int
	if depth == 0 {
		w := &walker{id: seq, label: name}
		r = w.step(seq, name)
	} else {
		r = chain(seq, depth-1, name, &item{Name: name, Gen: local})
	}
	if ia != nil && even {
		r++
	}
	return r + int(half) + len(sl) + len(tag)
}

func root(seq, depth int) int {
	tag := "root-" + strconv.Itoa(seq)
	return chain(seq, depth, tag, &item{Name: tag, Gen: seq})
}

// grow は、大きなフレームで goroutine のスタックを伸ばしてから戻る（伸びたスタックは GC まで縮まない）。
//
//go:noinline
func grow(n int) int {
	var pad [1024]byte
	pad[n%1024] = byte(n)
	if n == 0 {
		return int(pad[0])
	}
	return grow(n-1) + int(pad[n%1024])
}

func main() {
	n, _ := strconv.Atoi(os.Args[2])
	depth, _ := strconv.Atoi(os.Args[3])
	switch os.Args[1] {
	case "check":
		for seq := 1; seq <= n; seq++ {
			done := make(chan int)
			go func() {
				if len(os.Args) > 4 && os.Args[4] == "grow" {
					sink += grow(32)
				}
				done <- root(seq, depth)
			}()
			sink += <-done
			time.Sleep(5 * time.Millisecond)
		}
	case "cost":
		seq := 0
		for i := 0; i < n; i++ {
			c := 0
			t0 := time.Now()
			for time.Since(t0) < time.Second {
				for j := 0; j < 100; j++ {
					seq++
					sink += root(seq, depth)
				}
				c += 100
			}
			fmt.Printf("%d %.1f\n", i, float64(time.Since(t0).Nanoseconds())/float64(c))
		}
	}
}
