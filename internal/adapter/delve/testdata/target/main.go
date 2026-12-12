// Command target は、Delve の Tracer の契約テストで取り付ける小さなプログラム。標準入力の1行ごとに handle を1回呼び、
// 結果を標準出力に1行書く。テストは -gcflags=all=-N -l でビルドする（contract_delve_test.go）。
package main

import (
	"bufio"
	"fmt"
	"os"
)

type request struct {
	Name     string
	Replicas int
}

func handle(r *request) int {
	total := r.Replicas * 2
	return total
}

func main() {
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		r := &request{Name: sc.Text(), Replicas: 3}
		fmt.Println("handled", r.Name, handle(r))
	}
}
