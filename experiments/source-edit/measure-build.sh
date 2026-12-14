#!/usr/bin/env bash
# measure-build.sh は、1つのコンポーネントを書き換えてビルドし直す時間を測る（docs/experiments/0026-source-edit.md）。
#
# 使い方: measure-build.sh <Kubernetes の作業ツリー> <WHAT（例: cmd/kube-scheduler）> <結果の CSV>
#
# 測る組み合わせ（どれも make WHAT=<WHAT> DBG=1、kaidoku-dev の builder/kubernetes と同じ）:
#   cold        : ビルドのキャッシュを消したあとで、書き換えなし。Kubernetes の make はビルドのキャッシュを作業ツリーの中
#                 （_output/local/go/cache/build、hack/lib/golang.sh の GOCACHE）に置くので、そこだけを消す
#   warm        : 続けて、書き換えなし
#   edit-leaf   : コンポーネントだけが使うファイル（デフォルトは pkg/scheduler/schedule_one.go の ScheduleOne）の関数の前に
#                 コメントを1行足す（ソースを直接書き換える。案A・案B）
#   edit-deep   : apimachinery の runtime/scheme.go の Default の前にコメントを1行足す（多くのパッケージが import する）
#   overlay-leaf: 同じ場所にコメントを2行足したものを、ソースは変えず go build -overlay で重ねる（案C、GOFLAGS で渡す）
#   worktree-shared-cache: git worktree で別のディレクトリに作業ツリーを作り（案B）、コメントを3行足して、元の作業ツリーの
#                 キャッシュを GOCACHE で共有してビルドする。共有しなければ、新しい作業ツリーのキャッシュは空なので cold と同じ
# 書き換えたファイルは測るたびに git checkout で戻す。環境変数 DWARFLINE に dwarfline/ をビルドしたバイナリを渡す。Go は GOTOOLCHAIN で .go-version の版を使う。
# モジュールのキャッシュ（GOTOOLCHAIN で取ってくる Go 本体が入る）は作業ツリーの外の GOMODCACHE に固定し、測る前に取っておく。
# Kubernetes の make は GOMODCACHE が未設定だと作業ツリーの中（_output/local/go/cache/mod）に置くので、そのままだと cold と
# 案Bの値に Go 本体のダウンロードの時間が入ってしまう。
set -euo pipefail

tree=$1
what=$2
out=$3
overlay_dir=$(mktemp -d)
wt="$tree-wt-$$"
cleanup() {
	rm -rf "$overlay_dir"
	if [[ -d $wt ]]; then git -C "$tree" worktree remove --force "$wt"; fi
	git -C "$tree" checkout -q -- "$leaf" "$deep"
}

export GOTOOLCHAIN="go$(cat "$tree/.go-version")"
export GOMODCACHE=${GOMODCACHE:-$HOME/.cache/kaidoku-source-edit/mod}
(cd "$tree" && go version >/dev/null)
# 書き換えるコンポーネントのファイルと関数。kube-apiserver では LEAF などを環境変数で渡す（README の手順）。
leaf=${LEAF:-pkg/scheduler/schedule_one.go}
leaf_func=${LEAF_FUNC:-'func (sched *Scheduler) ScheduleOne('}
leaf_symbol=${LEAF_SYMBOL:-'k8s.io/kubernetes/pkg/scheduler.(*Scheduler).ScheduleOne'}
deep=staging/src/k8s.io/apimachinery/pkg/runtime/scheme.go
trap cleanup EXIT

# insert_before <ファイル> <関数の宣言の行に含まれる文字列> <足す行> <出力先>: 関数の宣言の前に1行足したファイルを書く。
# 足すのはコメントの行にし、動きは変えずに関数の行だけを1つずらす（ビルドに入ったかをデバッグ情報の行で確かめるため）。
insert_before() {
	awk -v pat="$2" -v line="$3" '!done && index($0, pat) { print line; done = 1 } { print }' "$1" >"$4"
}

measure() {
	local label=$1
	local s e
	s=$(date +%s.%N)
	(cd "$tree" && make WHAT="$what" DBG=1 >/dev/null 2>&1)
	e=$(date +%s.%N)
	# 関数の入口の行（書き換えで1行か2行ずれる）を、ビルドしたバイナリのデバッグ情報から読む。
	local line
	line=$("$DWARFLINE" "$tree/_output/bin/$(basename "$what")" "$leaf_symbol" "$(basename "$leaf")" | sed -n 's/.* line=\([0-9]*\)$/\1/p')
	printf '%s,%s,%.1f,%s\n' "$what" "$label" "$(echo "$e - $s" | bc)" "$line" | tee -a "$out"
}

[[ -f $out ]] || echo "what,case,seconds,leaf_line" >"$out"

rm -rf "$tree/_output/local/go/cache/build"
measure cold
measure warm

insert_before "$tree/$leaf" "$leaf_func" '// kaidoku-edit' "$overlay_dir/leaf.go"
cp "$overlay_dir/leaf.go" "$tree/$leaf"
measure edit-leaf
git -C "$tree" checkout -q -- "$leaf"
measure warm-after-revert

insert_before "$tree/$deep" 'func (s *Scheme) Default(' '// kaidoku-edit' "$overlay_dir/deep.go"
cp "$overlay_dir/deep.go" "$tree/$deep"
measure edit-deep
git -C "$tree" checkout -q -- "$deep"
measure warm-after-revert

# 案C: ソースは変えずに重ねる。パスは絶対パス（go build -overlay の決まり）。edit-leaf のビルドのキャッシュに
# 当たらないよう、別の中身（2行足す）にする。
insert_before "$tree/$leaf" "$leaf_func" '// kaidoku-overlay
// kaidoku-overlay' "$overlay_dir/leaf.go"
printf '{"Replace":{"%s":"%s"}}\n' "$tree/$leaf" "$overlay_dir/leaf.go" >"$overlay_dir/overlay.json"
GOFLAGS="-overlay=$overlay_dir/overlay.json" measure overlay-leaf
measure warm-after-overlay

# 案B: 別のディレクトリの作業ツリー。ビルドのキャッシュは元の作業ツリーのものを共有する（モジュールのキャッシュは上で固定済み）。
git -C "$tree" worktree add -q --detach "$wt"
insert_before "$wt/$leaf" "$leaf_func" '// kaidoku-worktree
// kaidoku-worktree
// kaidoku-worktree' "$overlay_dir/wt.go"
cp "$overlay_dir/wt.go" "$wt/$leaf"
GOCACHE="$tree/_output/local/go/cache/build" tree="$wt" measure worktree-shared-cache
git -C "$tree" worktree remove --force "$wt"
