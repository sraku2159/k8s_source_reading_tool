#!/usr/bin/env bash
# 関連付けのルールの要の部分に変異を入れ、テストが落ちることを確かめてから元に戻す（docs/experiments/README.md の決まり）。
# 落ちなかった変異があれば終了コード 1 で終わる。使い方: ./mutate.sh（Go はリポジトリの mise.toml の版）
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
  if go test -count=1 . >/dev/null 2>&1; then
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
# Lost のイベントを除く判定（e.Lost > 0）は、Lost のイベントが Probe を持たず、どの端の Probe とも合わないので、
# 外してもテストでは見分けられない。変異の対象にしていない。
for f in "${FILES[@]}"; do cp "$f.orig" "$f"; done
go test -count=1 . >/dev/null 2>&1 && echo "restored: tests pass" || { echo "restored: tests FAIL"; fail=1; }
exit $fail
