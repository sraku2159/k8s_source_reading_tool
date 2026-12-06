#!/usr/bin/env bash
# 案C の規則（internal/correlate/c.go）に1つずつ変異を入れ、単体テストが落ちることを確かめる。
# Mac でもマシンの中でも動く。終わると c.go を元に戻す。
#
#   ./mutate.sh
set -u
cd "$(dirname "$0")" || exit 1
f=internal/correlate/c.go
bak="$(mktemp)"
out="$(mktemp)"
cp "$f" "$bak"
run() {
  local name="$1" from="$2" to="$3"
  cp "$bak" "$f"
  python3 - "$f" "$from" "$to" <<'EOF'
import sys
p, a, b = sys.argv[1:]
s = open(p).read()
assert s.count(a) == 1, a
open(p, "w").write(s.replace(a, b))
EOF
  if ! go vet ./internal/correlate/ >"$out" 2>&1; then
    echo "BUILD OR VET FAILED (not a valid mutant): $name"; head -3 "$out"; return
  fi
  if go test ./internal/correlate/ >"$out" 2>&1; then
    echo "MUTANT SURVIVED: $name"
  else
    echo "killed: $name -> $(grep -o -- '--- FAIL: [A-Za-z_]*' "$out" | sed 's/--- FAIL: //' | sort -u | tr '\n' ' ')"
  fi
}
run "qMerged のとき何も結ばない" \
  'if !ok || (b.Point != "qMerged" && b.Point != "qInsert") {' \
  'if !ok || b.Point == "qMerged" || (b.Point != "qMerged" && b.Point != "qInsert") {'
run "qTouch と qPushed を使わない（いつも積み直しを探す）" \
  'if f, ok := nextOf(b); ok && f.Point == follow {' \
  'if f, ok := nextOf(b); len(k) < 0 && ok && f.Point == follow {'
run "qTouch を使わない" \
  'follow := "qTouch"' \
  'follow := "qNone"'
run "積み直しを探さない" \
  'return e.Point == "qRequeue" && e.Vars["item"] == k })' \
  'return len(k) < 0 && e.Point == "qRequeue" && e.Vars["item"] == k })'
run "分岐の回より後の sync の条件を外す" \
  'isSync(e) && e.Vars["key"] == k && e.Stop > stop' \
  'isSync(e) && e.Vars["key"] == k && e.Stop >= stop'
run "分岐を使わない（前後関係だけ）" \
  'if !opts.AddBranch || !hasBranch {' \
  'if !opts.AddBranch || !hasBranch || len(k) > 0 {'
run "ハンドラの goroutine を使わない" \
  'if !opts.GoroutineInCall {' \
  'if !opts.GoroutineInCall || len(k) > 0 {'
cp "$bak" "$f"
rm -f "$bak" "$out"
go test ./internal/correlate/ >/dev/null && echo "restored: tests pass"
