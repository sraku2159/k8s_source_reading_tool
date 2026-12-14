#!/usr/bin/env bash
# measure-many.sh は、書き換えを何回も重ねたときのビルドの時間とビルドのキャッシュの増え方を測る
# （docs/decisions/0029-source-edit-versions.md の「前提と制約」）。
#
# 使い方: measure-many.sh <Kubernetes の作業ツリー> <結果の CSV>
#
# どれも make WHAT=cmd/kube-scheduler DBG=1 に GOFLAGS=-overlay=... を付けてビルドする（案C）。ソースは変えない。
#   repeat-N : pkg/scheduler/schedule_one.go の ScheduleOne の前にコメントを N+2 行足したものを重ねる。
#              N ごとに中身が違うので、毎回キャッシュに当たらない（書き換えを10回続けたときに当たる）
#   back-1   : repeat-1 と同じ中身にもう一度戻す（前の書き換えに戻したときに当たる）
#   files-K  : pkg/scheduler/framework/plugins/ の K 個のパッケージのファイルに、それぞれ先頭にコメントを1行足して一度に重ねる
#   cache_bytes は、測ったあとの作業ツリーの中のビルドのキャッシュ（_output/local/go/cache/build）の大きさ（du -sb）。
# モジュールのキャッシュは measure-build.sh と同じく作業ツリーの外に固定する。DWARFLINE は使わない。
set -euo pipefail

tree=$1
out=$2
overlay_dir=$(mktemp -d)
trap 'rm -rf "$overlay_dir"' EXIT

export GOTOOLCHAIN="go$(cat "$tree/.go-version")"
export GOMODCACHE=${GOMODCACHE:-$HOME/.cache/kaidoku-source-edit/mod}
(cd "$tree" && go version >/dev/null)

leaf=pkg/scheduler/schedule_one.go
cache="$tree/_output/local/go/cache/build"

# overlay_json <出力先> <元のファイル（相対パス）と置き場のファイルの組の並び>: go build -overlay の JSON を書く。
overlay_json() {
	local dst=$1
	shift
	local sep='' body=''
	while (($# > 0)); do
		body+="$sep\"$tree/$1\":\"$2\""
		sep=','
		shift 2
	done
	printf '{"Replace":{%s}}\n' "$body" >"$dst"
}

measure() {
	local label=$1 files=$2 json=$3
	local s e
	s=$(date +%s.%N)
	(cd "$tree" && GOFLAGS="-overlay=$json" make WHAT=cmd/kube-scheduler DBG=1 >/dev/null 2>&1)
	e=$(date +%s.%N)
	printf '%s,%s,%.1f,%s\n' "$label" "$files" "$(echo "$e - $s" | bc)" "$(du -sb "$cache" | cut -f1)" | tee -a "$out"
}

[[ -f $out ]] || echo "case,files,seconds,cache_bytes" >"$out"

# 前の状態に左右されないよう、書き換えなしで一度ビルドしてキャッシュを温めておく。
(cd "$tree" && make WHAT=cmd/kube-scheduler DBG=1 >/dev/null 2>&1)
printf 'base,0,,%s\n' "$(du -sb "$cache" | cut -f1)" | tee -a "$out"

for n in $(seq 1 10); do
	f="$overlay_dir/leaf-$n.go"
	awk -v n=$((n + 2)) '!done && index($0, "func (sched *Scheduler) ScheduleOne(") { for (i = 0; i < n; i++) print "// kaidoku-many"; done = 1 } { print }' "$tree/$leaf" >"$f"
	overlay_json "$overlay_dir/o.json" "$leaf" "$f"
	measure "repeat-$n" 1 "$overlay_dir/o.json"
done

overlay_json "$overlay_dir/o.json" "$leaf" "$overlay_dir/leaf-1.go"
measure back-1 1 "$overlay_dir/o.json"

mapfile -t plugin_files < <(for d in "$tree"/pkg/scheduler/framework/plugins/*/; do
	[[ $d == */testing/ ]] && continue
	find "$d" -maxdepth 1 -name '*.go' ! -name '*_test.go' | sort | head -1
done)
for k in 1 5 20; do
	args=()
	for p in "${plugin_files[@]:0:k}"; do
		rel=${p#"$tree"/}
		dst="$overlay_dir/files-$k-$(echo "$rel" | tr / _)"
		{ echo "// kaidoku-files-$k"; cat "$p"; } >"$dst"
		args+=("$rel" "$dst")
	done
	overlay_json "$overlay_dir/o.json" "${args[@]}"
	measure "files-$k" "$k" "$overlay_dir/o.json"
done
