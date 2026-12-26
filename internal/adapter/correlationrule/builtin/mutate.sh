#!/usr/bin/env bash
# 関連付けのルールの要の部分に変異を入れ、テストが落ちることを確かめてから元に戻す（docs/experiments/README.md の決まり）。
# 落ちなかった変異があれば終了コード 1 で終わる。組み込みのルールは rules.yaml を go:embed で組み込むので、YAML に変異を入れて go test を走らせる。使い方: ./mutate.sh（Go はリポジトリの mise.toml のバージョン）
# RUN=<正規表現> を渡すと、その名前のテストだけで確かめる（例: RUN=TestRecord で実機の記録のテストだけ）。
set -uo pipefail
cd "$(dirname "$0")"
FILES=(rule.go rules.yaml)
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
mutate "etcd の revision を比べない" rules.yaml 'fields: [key, revision]' 'fields: [key]'
mutate "コンポーネントを分けない" rule.go 'if r.def.SameComponent {' 'if false {'
mutate "前後を見ない" rule.go 'if r.def.Ordered && to.Time.Before(from.Time) {' 'if false {'
mutate "取り出しで workqueue のまとまりを閉じない" rule.go $'closeGroup(v)\n\t\t\tcontinue' 'continue'
mutate "ScheduleOne から binding cycle へ goroutine だけで結ぶ" rules.yaml '{probe: scheduler-schedule-one, fields: [uid, "$goroutine"]}' '{probe: scheduler-schedule-one, fields: ["$goroutine"]}'
mutate "ScheduleOne から binding cycle へ UID だけで結ぶ" rules.yaml 'fields: [uid, parentGoroutine]' 'fields: [uid]'
mutate "etcd の受信を goroutine で分けない" rules.yaml 'fields: [key, "$goroutine"]' 'fields: [key]'
mutate "watch の通知と受信を結ばない" rules.yaml $'      - {from: {probe: etcd-watch-notify, fields: [key, revision]}, to: {probe: apiserver-etcd-watch-recv, fields: [key, revision]}}\n' ''
mutate "同じ goroutine の次のイベントかを見ない（Next）" rule.go 'm.next = m.next || (ok && n == l.To)' 'm.next = true'
mutate "次のイベントをコンポーネントで分けない" rule.go 'k := g{e.Component, e.Goroutine}' 'k := g{"", e.Goroutine}'
mutate "続きの行を通っても積み直しに結ぶ（UnlessNext を見ない）" rule.go 'if ok && slices.Contains(edge.UnlessNext, events[n].Probe) {' 'if false {'
mutate "途中の段階を観測していても前後を直接結ぶ（UnlessObserved を見ない）" rule.go 'if slices.ContainsFunc(edge.UnlessObserved, func(p domain.ProbeID) bool { return observed[p] }) {' 'if false {'
mutate "作成を、前で最も近い sync ではなく後で最も近い作成に絞る（Latest を見ない）" rule.go $'case edge.Latest:\n\t\t\tm.latest = true' $'case edge.Latest:\n\t\t\tm.nearest = true'
mutate "前で最も近い sync ではなく最も遠い sync に結ぶ" rule.go 'return tx.After(ty)' 'return tx.Before(ty)'
mutate "持ち主のキーを引かない（Via を見ない）" rule.go 'if edge.Via != nil && !r.via(events, from, to, *edge.Via) {' 'if false {'
mutate "持ち主を UID で選ばない" rule.go 'if e.Extracted[v.Match] != want {' 'if false {'
mutate "値の区切りを端ごとに変えない（Sep を見ない）" rule.go 'sep := ep.Sep' 'sep := ""'
mutate "Pod 以外の書き込みも sync に結ぶ" rules.yaml $'  - name: kcm-owner-uid\n    kind: uid\n    require: {resource: "pods"}\n' $'  - name: kcm-owner-uid\n    kind: uid\n'
mutate "Touch した追加を積み直しにも結ぶ" rules.yaml ', unlessNext: [kcm-workqueue-touch]' ''
mutate "Done の積み直しから sync へ結ばない" rules.yaml $'      - {from: {probe: kcm-workqueue-requeue, fields: [key]}, to: {probe: kcm-deployment-sync, fields: [key]}}\n' ''
mutate "まとまった追加だけでなく、待ちに入れた追加も sync へ直接結ぶ" rules.yaml 'unlessNext: [kcm-workqueue-merged, kcm-workqueue-insert]' 'unlessNext: [kcm-workqueue-merged]'
mutate "queue への追加を、やり直しの assume に結ばない" rules.yaml 'to: {probe: scheduler-assume, fields: [uid]}, latest: true' 'to: {probe: scheduler-assume, fields: [uid]}'
mutate "assume を、後のすべての bind に結ぶ相手として選ぶ（前で最も近い assume に絞らない）" rules.yaml 'to: {probe: scheduler-binder-bind, fields: [namespace, name], sep: "/"}, latest: true' 'to: {probe: scheduler-binder-bind, fields: [namespace, name], sep: "/"}'
mutate "UID のない bind を、名前空間を見ずに結ぶ" rules.yaml '{probe: scheduler-assume, fields: [namespace, name], sep: "/"}, to: {probe: scheduler-binder-bind, fields: [namespace, name], sep: "/"}' '{probe: scheduler-assume, fields: [name], sep: "/"}, to: {probe: scheduler-binder-bind, fields: [name], sep: "/"}'
mutate "bind まで進まなかった assume も、次の binding cycle に結ぶ" rules.yaml 'to: {probe: scheduler-binding-cycle, fields: [uid]}, latest: true' 'to: {probe: scheduler-binding-cycle, fields: [uid]}'
mutate "bind まで進まなかった assume も、次の bind に結ぶ" rules.yaml 'to: {probe: scheduler-bind, fields: [uid]}, latest: true' 'to: {probe: scheduler-bind, fields: [uid]}'
mutate "bind の関数を観測できるバージョンでも、assume と bind を名前で結ぶ" rules.yaml 'fields: [namespace, name], sep: "/"}, latest: true, unlessObserved: [scheduler-bind]' 'fields: [namespace, name], sep: "/"}, latest: true'
mutate "bind の関数を観測できるバージョンでも、assume から status の更新へ結ぶ" rules.yaml 'to: {probe: apiserver-pod-status, fields: [uid]}, unlessObserved: [scheduler-bind]' 'to: {probe: apiserver-pod-status, fields: [uid]}'
mutate "queue への追加を観測できるバージョンでも、watch のイベントから assume へ結ぶ" rules.yaml ', unlessObserved: [scheduler-queue-add]' ''
# Lost のイベントを除く判定（e.Lost > 0）は、Lost のイベントが Probe を持たず、どの端の Probe とも合わないので、
# 外してもテストでは見分けられない。変異の対象にしていない。
for f in "${FILES[@]}"; do cp "$f.orig" "$f"; done
go test -count=1 . >/dev/null 2>&1 && echo "restored: tests pass" || { echo "restored: tests FAIL"; fail=1; }
exit $fail
