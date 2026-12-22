// Command target は、引数と環境変数を出して終了コード 3 で終わる、hold のテスト用のプログラム。HOLD_TEST_SLEEP があれば、
// 始めの行を出したあと、その時間だけ眠る。
package main

import (
	"fmt"
	"os"
	"time"
)

func main() {
	fmt.Println("started")
	d, _ := time.ParseDuration(os.Getenv("HOLD_TEST_SLEEP"))
	time.Sleep(d)
	fmt.Println(os.Args[1:], os.Getenv("HOLD_TEST"))
	os.Exit(3)
}
