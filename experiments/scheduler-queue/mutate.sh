#!/usr/bin/env bash
# 関連付けの規則（internal/correlate/correlate.go）、形の定義（shape.go）、関連付けに使わなかった観測での確認
# （checks.go）に1つずつ変異を入れ、単体テストが落ちることを確かめる。Issue #3 の
# experiments/goroutine-corr/mutate.sh にならった。Mac でもマシンの中でも動く。途中で止めても、変えたファイルを元に戻す。
#
# 入れていない変異: 関連付けの根拠の値（Link.Value）を、イベントから読んだ値ではなく Pod の値（tr.Pod.UID、
# tr.Pod.RV）から作る変異は、単体テストでは見分けられない。関連付けの条件（同じ UID で、受信は同じ
# resourceVersion）のもとでは、どちらも同じ値になる等価な変異だからである。
#
#   ./mutate.sh
set -euo pipefail
cd "$(dirname "$0")"
FILES=(internal/correlate/correlate.go internal/correlate/shape.go internal/correlate/checks.go)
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
# run <名前> <ファイル> <置き換え元> <置き換え先> [<置き換え元> <置き換え先>...]
run() {
  local name="$1" file="$2"
  shift 2
  restore
  # 置き換え元がちょうど1つ見つからないときは、変異を入れられないのでエラーで止める。
  if ! python3 - "$file" "$@" <<'EOF'
import sys
p, pairs = sys.argv[1], sys.argv[2:]
s = open(p).read()
for a, b in zip(pairs[0::2], pairs[1::2]):
    n = s.count(a)
    if n != 1:
        sys.exit(f"{p}: the text to replace was found {n} times: {a!r}")
    s = s.replace(a, b)
open(p, "w").write(s)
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
    echo "killed: $name -> $(grep -o -- '--- FAIL: [A-Za-z0-9_]*' "$OUT" | sed 's/--- FAIL: //' | sort -u | tr '\n' ' ')"
  fi
}

C=internal/correlate/correlate.go
S=internal/correlate/shape.go
K=internal/correlate/checks.go

# 関連付けの規則（レビューで残った5つを含む）。
run "受信の resourceVersion を比べない" "$C" \
  'case i == 1 && ev.Point == PointRecv && f.RV == tr.Pod.RV:' \
  'case i == 1 && ev.Point == PointRecv:'
run "binding cycle の goroutine の ID を比べない" "$C" \
  '&& inBindingCycle(prev) && prev.GID == ev.GID:' \
  '&& inBindingCycle(prev):'
run "binding cycle を最初の関数で見分けない" "$C" \
  'return ev != nil && ev.StartFunc == bindingCycleStart' \
  'return ev != nil'
run "Seq の順に並べない" "$C" \
  'sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Seq < sorted[j].Seq })' \
  '_ = sort.SliceStable'
run "binding cycle のステップを UID でなく直前の Pod に入れる" "$C" \
  '	var res Result
	for i := range sorted {' \
  '	var res Result
	lastTi := 0
	for i := range sorted {' \
  '		traces[ti].Steps = append(traces[ti].Steps, Step{Label: ev.Point, Event: ev})' \
  '		if inBindingCycle(ev) {
			ti = lastTi
		}
		lastTi = ti
		traces[ti].Steps = append(traces[ti].Steps, Step{Label: ev.Point, Event: ev})'
run "途中のステップを入れない" "$C" \
  '		traces[ti].Steps = append(traces[ti].Steps, Step{Label: ev.Point, Event: ev})' \
  '		if ev.Point == PointRecv || ev.Point == PointBind {
			traces[ti].Steps = append(traces[ti].Steps, Step{Label: ev.Point, Event: ev})
		}'
run "binderBind がなくても binding の POST を結ぶ" "$C" \
  '		if hasBinding && sender >= 0 {
			bb := b
			tr.Steps = append(tr.Steps, Step{Label: LabelBindingPOST, Audit: &bb})' \
  '		if hasBinding {
			bb := b
			tr.Steps = append(tr.Steps, Step{Label: LabelBindingPOST, Audit: &bb})'
run "受信だけでつながったとみなす" "$C" \
  'tr.Complete = received && hasBinding && sender >= 0' \
  'tr.Complete = received'

# 形の定義。
run "受入条件の定義の形をいつも空にする" "$S" \
  'sh.Seq = strings.Join(kinds, " > ")' \
  'sh.Seq = ""'
run "並びを観測した順に並べない" "$S" \
  '		if a.pos != b.pos {
			return a.pos < b.pos
		}' \
  '		if a.pos != b.pos && len(items) < 0 {
			return a.pos < b.pos
		}'
run "監査ログのステップを関連付けの元の直後に置かない" "$S" \
  '					if p, ok := position(t.Steps[l.From], byStop); ok {
						it.pos = p
					}' \
  '					if p, ok := position(t.Steps[l.From], byStop); ok && len(items) < 0 {
						it.pos = p
					}'
run "そろっていないトレースの形に印を付けない" "$S" \
  '	if !sh.Complete {
		sh.Seq = incompletePrefix + sh.Seq' \
  '	if !sh.Complete && len(ts) < 0 {
		sh.Seq = incompletePrefix + sh.Seq'
run "Pod の数を確かめずにそろったとみなす" "$S" \
  'sh.Complete = len(ts) == replicas' \
  'sh.Complete = true'
run "提案の定義で数を比べない（種類があるかだけを比べる）" "$S" \
  'b.WriteString(strconv.Itoa(m[k]))' \
  'b.WriteString(strconv.Itoa(min(m[k], 1)))'
run "停止の番号の代わりに記録の順で並べる" "$S" \
  '	case s.Event != nil && byStop:
		return s.Event.Stop, true' \
  '	case s.Event != nil && byStop:
		return s.Event.Seq, true'
run "同じ停止の中を種類の名前の順に並べない" "$S" \
  '		if a.name != b.name {
			return a.name < b.name
		}
' \
  ''
run "2つの Pod を含む停止を数えない" "$S" \
  'if len(pods) >= 2 {' \
  'if len(pods) >= 3 {'
run "要るステップの数を比べない" "$S" \
  '		if n != replicas {' \
  '		if n != replicas && replicas < 0 {'

# 関連付けに使わなかった観測での確認。
run "ログと数を比べない" "$K" \
  'if want == nil || want.attempts != attempts || want.binds != binds {' \
  'if want == nil || (want.attempts != attempts && want.binds != binds && len(ts) < 0) {'
run "parentGoid を比べない" "$K" \
  'err == nil && p == sched {' \
  'err == nil && (p == sched || p >= 0) {'

restore
go test -count=1 ./internal/correlate/ >/dev/null
echo "restored: tests pass"
if [ "$survived" -gt 0 ]; then
  echo "$survived mutant(s) survived" >&2
  exit 1
fi
