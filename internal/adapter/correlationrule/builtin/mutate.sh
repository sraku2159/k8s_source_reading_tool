#!/usr/bin/env bash
# 関連付けのルールの要の部分に変異を入れ、テストが落ちることを確かめてから元に戻す（docs/experiments/README.md の決まり）。
# 落ちなかった変異があれば終了コード 1 で終わる。使い方: ./mutate.sh（Go はリポジトリの mise.toml の版）
# RUN=<正規表現> を渡すと、その名前のテストだけで確かめる（例: RUN=TestRecord で実機の記録のテストだけ）。
set -uo pipefail
cd "$(dirname "$0")"
FILES=(rule.go builtin.go)
for f in "${FILES[@]}"; do cp "$f" "$f.orig"; done
restore() { for f in "${FILES[@]}"; do mv "$f.orig" "$f"; done; }
trap restore EXIT
fail=0
mutate() { # <名前> <ファイル> <置き換え前> <置き換え後>
  for f in "${FILES[@]}"; do cp "$f.orig" "$f"; done
  python3 -I - "$2" "$3" "$4" <<'PY'
import sys
p, a, b = sys.argv[1:]
s = open(p).read()
assert a in s, "pattern not found: " + a
open(p, "w").write(s.replace(a, b))
PY
  if go test -count=1 ${RUN:+-run "$RUN"} . >/dev/null 2>&1; then
    echo "NOT KILLED: $1"; fail=1
  else
    echo "killed: $1"
  fi
}
mutate "失敗した Txn も結ぶ（Require を見ない）" rule.go 'ok && got != want {' 'ok && got != want && false {'
mutate "etcd の revision を比べない" builtin.go 'keyRev := []string{FieldKey, FieldRevision}' 'keyRev := []string{FieldKey}'
mutate "コンポーネントを分けない" rule.go 'if r.def.SameComponent {' 'if false {'
mutate "前後を見ない" rule.go 'if r.def.Ordered && to.Time.Before(from.Time) {' 'if false {'
mutate "取り出しで workqueue のまとまりを閉じない" rule.go $'closeGroup(v)\n\t\t\tcontinue' 'continue'
mutate "ScheduleOne から binding cycle へ goroutine だけで結ぶ" builtin.go 'FieldUID, FieldGoroutine),' 'FieldGoroutine),'
mutate "ScheduleOne から binding cycle へ UID だけで結ぶ" builtin.go 'FieldUID, FieldParentGoroutine)' 'FieldUID)'
mutate "etcd の受信を goroutine で分けない" builtin.go 'FieldKey, FieldGoroutine)' 'FieldKey)'
mutate "watch の通知と受信を結ばない" builtin.go '{From: ep(ProbeEtcdWatchNotify, keyRev...), To: ep(ProbeAPIServerEtcdWatchRecv, keyRev...)},' ''
mutate "同じ goroutine の次のイベントかを見ない（Next）" rule.go 'asNext = asNext || (ok && n == l.To)' 'asNext = true'
mutate "次のイベントをコンポーネントで分けない" rule.go 'k := g{e.Component, e.Goroutine}' 'k := g{"", e.Goroutine}'
mutate "続きの行を通っても積み直しに結ぶ（UnlessNext を見ない）" rule.go 'if ok && slices.Contains(edge.UnlessNext, events[n].Probe) {' 'if false {'
mutate "分岐の行を観測していても追加から sync へ直接結ぶ（UnlessObserved を見ない）" rule.go 'if slices.ContainsFunc(edge.UnlessObserved, func(p domain.ProbeID) bool { return observed[p] }) {' 'if false {'
mutate "作成を、前で最も近い sync ではなく後で最も近い作成に絞る（Latest を見ない）" rule.go $'case edge.Latest:\n\t\t\t\tasLatest = true' $'case edge.Latest:\n\t\t\t\tasNearest = true'
mutate "前で最も近い sync ではなく最も遠い sync に結ぶ" rule.go 'return tx.After(ty)' 'return tx.Before(ty)'
mutate "持ち主のキーを引かない（Via を見ない）" rule.go 'if edge.Via != nil && !r.via(events, from, to, *edge.Via) {' 'if false {'
mutate "持ち主を UID で選ばない" rule.go 'if e.Extracted[v.Match] != want {' 'if false {'
mutate "値の区切りを端ごとに変えない（Sep を見ない）" rule.go 'sep := ep.Sep' 'sep := ""'
mutate "Pod 以外の書き込みも sync に結ぶ" builtin.go $'\t\t\tRequire:       map[string]string{FieldResource: "pods"},\n' ''
mutate "Touch した追加を積み直しにも結ぶ" builtin.go 'UnlessNext: []domain.ProbeID{ProbeKCMWorkqueueTouch}' ''
mutate "Done の積み直しから sync へ結ばない" builtin.go '{From: ep(ProbeKCMWorkqueueRequeue, FieldKey), To: ep(ProbeKCMDeploymentSync, FieldKey)},' ''
# Lost のイベントを除く判定（e.Lost > 0）は、Lost のイベントが Probe を持たず、どの端の Probe とも合わないので、
# 外してもテストでは見分けられない。変異の対象にしていない。
for f in "${FILES[@]}"; do cp "$f.orig" "$f"; done
go test -count=1 . >/dev/null 2>&1 && echo "restored: tests pass" || { echo "restored: tests FAIL"; fail=1; }
exit $fail
