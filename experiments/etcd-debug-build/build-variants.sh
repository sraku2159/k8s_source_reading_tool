#!/usr/bin/env bash
# 案ごとに etcd をビルドし、時間とバイナリの大きさを results/build-times.tsv に残す。
# 使い方: ./build-variants.sh [案...]
# 案の名前は下の case を見る。毎回ビルドキャッシュを空にして測る（キャッシュなしの時間）。
# scripts/build.sh は etcd、etcdutl、etcdctl の3つを順にビルドする。直接 go build する案は etcd だけをビルドする。
set -euo pipefail
cd "$(dirname "$0")"
# shellcheck source=env.sh
source ./env.sh
RES="$PWD/results"
mkdir -p "$ETCD_OUT" "$RES"
variants=("$@")
[ ${#variants[@]} -gt 0 ] || variants=(default plain A A-N-only A-shim A-toolexec A-trimpath-off A-ldflags-sw B B-trimpath B-root)

SHA=$(git -C "$ETCD_SRC" rev-parse --short HEAD)
LDX="-X=go.etcd.io/etcd/api/v3/version.GitSHA=$SHA"
SHIM="$ETCD_OUT/shim"

# build.sh の BINDIR は、ソースのルートからの相対パスで渡す必要がある（build.sh が -o=../${BINDIR}/etcd と書くため）。
rel() { realpath --relative-to="$ETCD_SRC" "$1"; }

make_shims() {
  mkdir -p "$SHIM/bin"
  REAL_GO=$(command -v go)
  # go コマンドの差し替え。build のときだけ -gcflags=all=-N -l を足す。
  cat >"$SHIM/bin/go" <<EOF
#!/usr/bin/env bash
if [ "\${1:-}" = build ]; then shift; exec "$REAL_GO" build "-gcflags=all=-N -l" "\$@"; fi
exec "$REAL_GO" "\$@"
EOF
  # -toolexec に渡す。compile の呼び出しに -N -l を足す。
  cat >"$SHIM/toolexec.sh" <<'EOF'
#!/usr/bin/env bash
tool=$1
shift
case "$(basename "$tool")" in
compile) exec "$tool" -N -l "$@" ;;
*) exec "$tool" "$@" ;;
esac
EOF
  chmod +x "$SHIM/bin/go" "$SHIM/toolexec.sh"
}

build_one() {
  local v="$1" out="$ETCD_OUT/$1"
  rm -rf "$out"
  mkdir -p "$out"
  local bindir
  bindir=$(rel "$out")
  case "$v" in
  default) # etcd の既定のビルド（比較の基準）
    (cd "$ETCD_SRC" && BINDIR="$bindir" ./scripts/build.sh) ;;
  plain) # go build を直接呼ぶ。最適化あり、-trimpath あり、etcd だけ（B と時間を比べる基準）
    (cd "$ETCD_SRC/server" && CGO_ENABLED=0 go build -trimpath -ldflags="$LDX" -o "$out/etcd" .) ;;
  A) # 案A: scripts/build.sh に GO_BUILD_FLAGS で -gcflags=all=-N -l を渡す。build.sh が $GO_BUILD_FLAGS を引用符なしで展開するため、空白で割れて失敗する見込み
    (cd "$ETCD_SRC" && BINDIR="$bindir" GO_BUILD_FLAGS='-gcflags=all=-N -l' ./scripts/build.sh) ;;
  A-gcflags) # 案Aの変形: build.sh の GO_GCFLAGS に渡す（etcd v3.7.0 の build_lib.sh から。v3.6.8 にはない）
    (cd "$ETCD_SRC" && BINDIR="$bindir" GO_GCFLAGS='all=-N -l' ./scripts/build.sh) ;;
  A-N-only) # 案Aの変形: -N だけを渡す（空白を含まない）。インライン化は残る
    (cd "$ETCD_SRC" && BINDIR="$bindir" GO_BUILD_FLAGS='-gcflags=all=-N' ./scripts/build.sh) ;;
  A-shim) # 案Aの変形: PATH の先頭に置いた go の差し替えで -gcflags=all=-N -l を足し、build.sh はそのまま使う
    make_shims
    (cd "$ETCD_SRC" && PATH="$SHIM/bin:$PATH" BINDIR="$bindir" ./scripts/build.sh) ;;
  A-toolexec) # 案Aの変形: GO_BUILD_FLAGS に -toolexec=<スクリプト> を渡し、compile に -N -l を足す
    make_shims
    (cd "$ETCD_SRC" && BINDIR="$bindir" GO_BUILD_FLAGS="-toolexec=$SHIM/toolexec.sh" ./scripts/build.sh) ;;
  A-trimpath-off) # 案Aの変形: GO_BUILD_FLAGS で -trimpath=false を渡して build.sh の -trimpath を打ち消せるか
    (cd "$ETCD_SRC" && BINDIR="$bindir" GO_BUILD_FLAGS='-trimpath=false -gcflags=all=-N' ./scripts/build.sh) ;;
  A-ldflags-sw) # 案Aの変形: リリースと同じ -s -w を GO_LDFLAGS で足したとき、デバッグ情報がどうなるか
    (cd "$ETCD_SRC" && BINDIR="$bindir" GO_LDFLAGS='-s -w' PATH="$SHIM/bin:$PATH" ./scripts/build.sh) ;;
  B) # 案B: go build を直接呼ぶ。-trimpath なし
    (cd "$ETCD_SRC/server" && CGO_ENABLED=0 go build -gcflags='all=-N -l' -ldflags="$LDX" -o "$out/etcd" .) ;;
  B-trimpath) # 案Bの変形: go build を直接呼び、-trimpath を付ける
    (cd "$ETCD_SRC/server" && CGO_ENABLED=0 go build -trimpath -gcflags='all=-N -l' -ldflags="$LDX" -o "$out/etcd" .) ;;
  B-root) # server のモジュールではなくルートのモジュールを対象にした場合
    (cd "$ETCD_SRC" && CGO_ENABLED=0 go build -gcflags='all=-N -l' -o "$out/etcd" .) ;;
  *)
    echo "不明な案: $v" >&2
    return 1 ;;
  esac
}

echo "# $(date -u +%FT%TZ) $(go version) etcd=$ETCD_VERSION nproc=$(nproc)" >>"${BUILD_TSV:-$RES/build-times.tsv}"
for v in "${variants[@]}"; do
  # A-ldflags-sw は shim の go（-N -l 入り）を使うので、shim を先に作っておく
  [ "$v" = A-ldflags-sw ] && make_shims
  [ -n "${KEEP_CACHE:-}" ] || go clean -cache || go clean -cache
  start=$(date +%s.%N)
  if build_one "$v" >"$RES/build-$v.log" 2>&1; then status=ok; else status=失敗; fi
  end=$(date +%s.%N)
  size=$(stat -c %s "$ETCD_OUT/$v/etcd" 2>/dev/null || echo なし)
  printf '%s\t%s\t%s\t%.1f s\t%s bytes\n' "$ETCD_VERSION" "$v${LABEL_SUFFIX:-}" "$status" "$(echo "$end - $start" | bc)" "$size" | tee -a "${BUILD_TSV:-$RES/build-times.tsv}"
done
