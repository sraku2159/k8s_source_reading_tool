// Package goroot は、Go 1.9 以前でデバッグ用のビルドをするときに、共有している Go のインストール先（mise の Go など）を書き換えずに
// 標準ライブラリを用意する（#907）。Kubernetes と etcd のビルドの方法が使う。
//
// Go 1.9 以前の go install と go build は、
//
//   - コンパイラの引数を対象のパッケージだけに絞れず（`-gcflags=all=` と対になる動きは Go 1.10 から。
//     https://go.dev/doc/go1.10#build ）、ビルドし直す標準ライブラリにも -N -l を付ける。-N -l の標準ライブラリは、リンクに
//     失敗したり、起動してすぐ落ちたりする。
//   - ビルドし直した標準ライブラリを GOROOT の pkg に書く。配布物の標準ライブラリは cgo を使うので、CGO_ENABLED=0 では必ず
//     ビルドし直す。
//
// そこで、ソースごとに専用の GOROOT を作り、ふつうの引数でビルドした標準ライブラリを先に置く。ソースや go コマンドは共有の Go への
// シンボリックリンクにするので、ディスクに増えるのは標準ライブラリの分（約 50 MB）だけになる。
package goroot

import _ "embed"

// script は、専用の GOROOT を用意してから、残りの引数のコマンドを、その Go で動かす。
//
//go:embed goroot.sh
var script string

// scriptName は、sh -c に渡す $0（エラーの表示に出る名前）。
const scriptName = "kaidoku-goroot"

// Command は、専用の GOROOT を dir（絶対パス）に用意してから command を動かすコマンドを返す。dir は、ほかのビルドと共有しない。
// installSuffix は、command が go に渡す -installsuffix の値。空でなければ、その標準ライブラリも用意する。使う Go は、このコマンドを
// 動かすときに PATH にあるもの。用意できていれば、次からはそのまま使う。
func Command(dir, installSuffix string, command ...string) []string {
	return append([]string{"sh", "-c", script, scriptName, dir, installSuffix}, command...)
}
