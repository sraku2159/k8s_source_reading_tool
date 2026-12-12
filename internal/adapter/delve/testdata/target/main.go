// Command target は、Delve の Tracer と Debugger の契約テストで取り付ける小さなプログラム。標準入力の1行ごとに handle を1回呼び、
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
	// Meta は、Debugger が止まったときに読む深さ（MaxVariableRecurse）より深い値を持たせ、LoadValue で開く値にする。
	Meta *meta
}

type meta struct {
	Owner *owner
}

type owner struct {
	Name string
}

func handle(r *request) int {
	total := r.Replicas * 2
	return total
}

func main() {
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		r := &request{Name: sc.Text(), Replicas: 3, Meta: &meta{Owner: &owner{Name: "owner-" + sc.Text()}}}
		fmt.Println("handled", r.Name, handle(r))
	}
}
