#!/usr/bin/env bash
# eBPF の Tracer の空間の決め方の要に変異を入れ、受入テストが落ちることを確かめる（#568。0027 の「実装での確かめ」）。
#   STACK_IGNORED: space.Classifier.Of が観測した goroutine のスタックの範囲を見ない（TestSpacesMatchBench）
#   ARENA_OUT:     ヒープのアリーナをいつも「外」と答える（TestSpacesMatchBench）
#   UNKNOWN_HEAP:  保存した記録の分からない空間を heap として読む（TestOldValuesHaveUnknownSpaces）
#   TWO_LOADS:     g.stack の lo と hi を 8 バイトずつ2回読む（TestStackRangeIsOneRead）
#   NONE:          変異なし（どれも通る）
# 変異はリポジトリの写しに入れる。元のファイルは変えない。root が要る。
# 使い方: tracer-mutate.sh <結果のファイル>
set -eu
out=$1
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../.." && pwd)
work=$(mktemp -d); trap 'rm -rf -- "$work"' EXIT
: > "$out"

# mut は、写しに変異 $1 を入れる。当たらなければ止める（当たらない変異は確かめにならない）。
mut() {
  local file expr
  case $1 in
    NONE) return ;;
    STACK_IGNORED) file=internal/adapter/tracer/ebpf/space/space.go; expr='s/	if stack.Contains(a) {/	if false \&\& stack.Contains(a) {/' ;;
    ARENA_OUT) file=internal/adapter/tracer/ebpf/space/space.go; expr='s/	case in:/	case in \&\& false:/' ;;
    UNKNOWN_HEAP) file=internal/adapter/internal/commonproto/commonproto.go; expr='/^func SpaceFromProto/,/^}/s/	return domain.SpaceUnknown/	return domain.SpaceHeap/' ;;
    TWO_LOADS) file=internal/adapter/tracer/ebpf/expr/values.go
      expr='s/	n, err2 := c.emit(Op{Code: OpConst, Imm: stackRangeBytes})/	_, err2 := c.emit(Op{Code: OpLoad, A: a, Imm: 8, Size: 8})/; s/	s, err3 := c.emit(Op{Code: OpBytes, A: a, B: n})/	s, err3 := c.emit(Op{Code: OpLoad, A: a, Size: 8})/' ;;
  esac
  local before; before=$(sha256sum "$work/src/$file")
  sed -i "$expr" "$work/src/$file"
  [ "$(sha256sum "$work/src/$file")" != "$before" ] || { echo "変異 $1 が $file に当たらない" >&2; exit 1; }
}

for m in NONE STACK_IGNORED ARENA_OUT UNKNOWN_HEAP TWO_LOADS; do
  rm -rf "$work/src"; mkdir -p "$work/src"
  git -C "$repo" archive HEAD | tar -x -C "$work/src"
  mut "$m"
  if (cd "$work/src" && go test -count=1 -run 'TestSpacesMatchBench|TestOldValuesHaveUnknownSpaces|TestStackRangeIsOneRead' \
    ./internal/adapter/tracer/ebpf/ ./internal/adapter/tracer/ebpf/expr/ ./internal/adapter/tracestore/file/ > "$work/log.txt" 2>&1); then
    result=pass
  else
    result=fail
  fi
  # ビルドできない変異は、テストが落ちても確かめにならない。
  ! grep -q 'build failed' "$work/log.txt" || { echo "変異 $m でビルドできない" >&2; cat "$work/log.txt" >&2; exit 1; }
  first=$(grep -m1 -E 'points to|want all unknown|want one read' "$work/log.txt" | sed 's/^ *//; s/"/\\"/g' || true)
  echo "{\"mutation\":\"$m\",\"result\":\"$result\",\"first_error\":\"$first\"}" | tee -a "$out"
done
