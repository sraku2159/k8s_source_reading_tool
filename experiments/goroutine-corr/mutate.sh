#!/usr/bin/env bash
# 関連付けの規則（internal/correlate/c.go）と形の定義（internal/correlate/correlate.go）に1つずつ変異を入れ、
# 単体テストが落ちることを確かめる。Mac でもマシンの中でも動く。途中で止めても、変えたファイルを元に戻す。
#
#   ./mutate.sh
set -euo pipefail
cd "$(dirname "$0")"
FILES=(internal/correlate/c.go internal/correlate/correlate.go)
BAK="$(mktemp -d)"
OUT="$(mktemp)"
for f in "${FILES[@]}"; do cp "$f" "$BAK/$(basename "$f")"; done

restore() {
  for f in "${FILES[@]}"; do cp "$BAK/$(basename "$f")" "$f"; done
}
cleanup() {
  restore
  rm -rf "$BAK" "$OUT"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

survived=0
run() {
  local name="$1" file="$2" from="$3" to="$4"
  restore
  # 置き換え元がちょうど1つ見つからないときは、変異を入れられないのでエラーで止める。
  if ! python3 - "$file" "$from" "$to" <<'EOF'
import sys
p, a, b = sys.argv[1:]
s = open(p).read()
n = s.count(a)
if n != 1:
    sys.exit(f"{p}: the text to replace was found {n} times: {a!r}")
open(p, "w").write(s.replace(a, b))
EOF
  then
    echo "ERROR: cannot apply mutant: $name" >&2
    exit 2
  fi
  if ! go vet ./internal/correlate/ >"$OUT" 2>&1; then
    echo "ERROR: mutant does not build or fails vet: $name" >&2
    head -5 "$OUT" >&2
    exit 2
  fi
  if go test -count=1 ./internal/correlate/ >"$OUT" 2>&1; then
    echo "MUTANT SURVIVED: $name"
    survived=$((survived + 1))
  else
    echo "killed: $name -> $(grep -o -- '--- FAIL: [A-Za-z_]*' "$OUT" | sed 's/--- FAIL: //' | sort -u | tr '\n' ' ')"
  fi
}

C=internal/correlate/c.go
S=internal/correlate/correlate.go
run "qMerged のとき何も結ばない" "$C" \
  'if !ok || (b.Point != "qMerged" && b.Point != "qInsert") {' \
  'if !ok || b.Point == "qMerged" || (b.Point != "qMerged" && b.Point != "qInsert") {'
run "qTouch と qPushed を使わない（いつも積み直しを探す）" "$C" \
  'if f, ok := nextOf(b); ok && f.Point == follow {' \
  'if f, ok := nextOf(b); len(k) < 0 && ok && f.Point == follow {'
run "qTouch を使わない" "$C" \
  'follow := "qTouch"' \
  'follow := "qNone"'
run "積み直しを探さない" "$C" \
  'return e.Point == "qRequeue" && e.Vars["item"] == k })' \
  'return len(k) < 0 && e.Point == "qRequeue" && e.Vars["item"] == k })'
run "分岐の回より後の sync の条件を外す" "$C" \
  'isSync(e) && e.Vars["key"] == k && e.Stop > stop' \
  'isSync(e) && e.Vars["key"] == k && e.Stop >= stop'
run "分岐を使わない（前後関係だけ）" "$C" \
  'if !opts.AddBranch || !hasBranch {' \
  'if !opts.AddBranch || !hasBranch || len(k) > 0 {'
run "ハンドラの goroutine を使わない" "$C" \
  'if !opts.GoroutineInCall {' \
  'if !opts.GoroutineInCall || len(k) > 0 {'
run "独立のまとまりの数で sync を数えない" "$C" \
  '			c.Counted--' \
  '			c.Counted -= 0'
run "形の定義で数を比べない（すべての種類をまとめる）" "$S" \
  '		if collapse[p] {' \
  '		if collapse != nil {'
run "形の定義で Pod の POST の繰り返しもまとめる" "$S" \
  '	"rscSync": true, "rscSyncGot": true, "rscSyncEnd": true,' \
  '	"rscSync": true, "rscSyncGot": true, "rscSyncEnd": true, "podCreate": true, "wroteAt[pods]": true, "rscAddPod": true,'
run "形の定義で更新のハンドラと enqueue もまとめる" "$S" \
  '	"rscSync": true, "rscSyncGot": true, "rscSyncEnd": true,' \
  '	"rscSync": true, "rscSyncGot": true, "rscSyncEnd": true, "dcUpdateDeployment": true, "qAdd": true, "dcEnqueue": true,'
run "形の定義で sync の繰り返しをまとめない" "$S" \
  '		if collapse[p] {' \
  '		if collapse[p] && len(p) < 0 {'
run "RequiredExact にほかの送信のステップを入れない" "$S" \
  '		if k != "" {
			all[k]++
		}' \
  '		if k != "" && (Owner(ev) == "?" || Owner(ev) == t.Sent.Name) {
			all[k]++
		}'
run "形にほかの送信のステップを入れない" "$S" \
  '		counts[ev.Point]++' \
  '		if o := Owner(ev); o != "?" && o != t.Sent.Name {
			continue
		}
		counts[ev.Point]++'

restore
go test -count=1 ./internal/correlate/ >/dev/null
echo "restored: tests pass"
if [ "$survived" -gt 0 ]; then
  echo "$survived mutant(s) survived" >&2
  exit 1
fi
