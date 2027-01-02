#!/bin/bash
# 本物のクラスタのシナリオを流し、結果を残す。終わった番号は飛ばすので、途中で止まっても同じコマンドをもう一度打てば続きから進む。
#   mac-verify/run.sh <番号> <playwright test に渡す引数...>
# クラスタが動いていなければ流さない（シナリオの準備の処理が、指定のバージョンでクラスタを起動してしまうため）。
set -u
here=$(cd "$(dirname "$0")" && pwd)
id=$1
shift
case " $* ${KAIDOKU_ERASE_DATA:-}" in *erase*|*" 1") echo "etcd のデータを消すシナリオは流しません"; exit 2 ;; esac
out=${KD_OUT:-$HOME/kaidoku-verify-20270103}/scenarios/$id
if [ -e "$out/done" ]; then
  echo "$id は終わっています: $(cat "$out/summary.txt")"
  exit 0
fi
if ! node "$here/state.mjs" --running; then
  echo "クラスタが動いていないので $id を流しません。手順の「止まったとき」を見てください。"
  exit 3
fi
version=$(node "$here/state.mjs" --version) || exit 3
cd "$here/../ui" || exit 1
rm -f scenarios/report/results.json
mkdir -p "$out"
echo "$(date '+%H:%M:%S') $id 開始（Kubernetes $version）: $*"
KAIDOKU_KUBERNETES_REF=$version npx --no-install playwright test -c playwright.scenarios.config.ts --retries=0 "$@" > "$out/log.txt" 2>&1
rc=$?
if [ ! -s scenarios/report/results.json ]; then
  echo "$id は結果が残りませんでした（終了コード $rc）。$out/log.txt の最後:"
  tail -20 "$out/log.txt"
  exit 1
fi
cp -R scenarios/report "$out/"
if [ "$rc" -ne 0 ]; then cp -R scenarios/results "$out/"; fi
node "$here/summary.mjs" scenarios/report/results.json | tee "$out/summary.txt"
echo "$rc" > "$out/done"
echo "$(date '+%H:%M:%S') $id 終了"
exit "$rc"
