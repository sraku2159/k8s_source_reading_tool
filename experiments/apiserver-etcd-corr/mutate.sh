#!/usr/bin/env bash
# 関連付けの規則の要の部分に変異を入れ、テストが落ちることを確かめてから元に戻す。
# 落ちなかった変異があれば終了コード 1 で終わる。
set -uo pipefail
cd "$(dirname "$0")"
F=internal/correlate/correlate.go
cp "$F" "$F.orig"
trap 'mv "$F.orig" "$F"' EXIT
fail=0
mutate() { # <名前> <置き換え前> <置き換え後>
  cp "$F.orig" "$F"
  python3 -I - "$F" "$2" "$3" <<'PY'
import sys
p, a, b = sys.argv[1:]
s = open(p).read()
assert a in s, "pattern not found: " + a
open(p, "w").write(s.replace(a, b, 1))
PY
  if GOTOOLCHAIN=${GOTOOLCHAIN:-go1.26.2} go test ./internal/correlate/ >/dev/null 2>&1; then
    echo "NOT KILLED: $1"; fail=1
  else
    echo "killed: $1"
  fi
}
mutate "keyrev: revision を比べない" 'k := kr{s.Key, s.Rev}' 'k := kr{s.Key, 0}'
mutate "keyrev: キーを比べない" 'k := kr{s.Key, s.Rev}' 'k := kr{"", s.Rev}'
mutate "keyrev: 失敗した Txn も関連付ける" 'if (s.Kind == ASWrite || s.Kind == EtcdRecv) && !s.Succeeded {' 'if false {'
mutate "keyrev: watch の通知と受信をつながない" 'pair(EtcdWatch, ASWatchRecv)' ''
mutate "steps: Txn の応答の revision を受信に付けない" 'steps[i].Rev = atoi' '_ = atoi'
mutate "steps: Send の2つ目以降のイベントを捨てる" 'for i := 0; i < n && i < 3; i++ {' 'for i := 0; i < n && i < 1; i++ {'
mutate "steps: sendLoop のイベントの revision を読まない" 'base.Key, base.Rev = v["string(evs[i].Kv.Key)"], atoi(v["evs[i].Kv.ModRevision"])' 'base.Key = v["string(evs[i].Kv.Key)"]'
mutate "traceparent: goroutine の最初の Txn のヘッダーを使う" 'lastHeader[s.GID] = s' 'if _, ok := lastHeader[s.GID]; !ok { lastHeader[s.GID] = s }'
# メソッドが Txn であることの確かめ（Range のヘッダーを使わない）は、同期の呼び出しでは Txn のヘッダーが必ず後に来て
# 上書きするので、外してもテストでは見分けられない。変異の対象にしていない。
cp "$F.orig" "$F"
GOTOOLCHAIN=${GOTOOLCHAIN:-go1.26.2} go test ./internal/correlate/ >/dev/null 2>&1 && echo "restored: tests pass" || { echo "restored tests FAIL"; fail=1; }
exit $fail
