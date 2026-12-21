#!/bin/sh
# 記録中のイベントの取りこぼしを測る（docs/experiments/0028-event-loss.md）。リポジトリの直下で root で動かす。
# 1つ目の引数に結果を置くディレクトリを書く。条件ごとに TestEventLoss を1回ずつ動かし、出力を1行ずつ残す。
set -eu
out=$1
mkdir -p "$out"
run() {
	name=$1
	shift
	env "$@" go test -tags experiment -run TestEventLoss -count=1 -v ./internal/adapter/tracer/ebpf/ |
		grep 'detail=' | sed 's/^ *loss_experiment_linux_test.go:[0-9]*: //' >"$out/$name.txt"
	cat "$out/$name.txt"
}
for rate in 25000 37500 50000 75000 100000; do
	run "rate-$rate" KAIDOKU_LOSS_GOROUTINES=2 KAIDOKU_LOSS_RATE=$rate
done
run unlimited KAIDOKU_LOSS_GOROUTINES=1
