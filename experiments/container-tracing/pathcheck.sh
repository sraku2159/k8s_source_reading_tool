#!/usr/bin/env bash
# ソースのパスの対応を確かめる。ビルドの箱で /src に置いてビルドしたバイナリのコアダンプを、別の箱（送る側の代役）で dlv core で開き、
# list で、ソース（/src）、Go の標準ライブラリ（GOROOT）、モジュールのキャッシュ（GOMODCACHE）の3つの根の下のファイルが読めるかを見る。
# 使い方: pathcheck.sh <結果の場所> <kcm のコア> <etcd のコア>   （コアは $KCORES の中の名前）
set -u
out=$1; kcm=$2; etcd=$3
KBIN=${KBIN:-/work/bin}; KSRC=${KSRC:-/work/src}; KCORES=${KCORES:-/work/cores}; KGOROOT=${KGOROOT:-/work/goroot}
mkdir -p "$out"
DLV=/opt/kaidoku/bin/dlv               # v1.27.2（Go 1.25〜1.27 のビルド用。k8s は Go 1.26.2）
DLV124=/opt/kaidoku/bin/dlv-v1.26.3    # Go 1.24 のビルド用（etcd）。0005 の「Delve の版は Go の版で選ぶ」
K='k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment'
B='go.etcd.io/bbolt.(*DB).Begin'
box() { docker run --rm --network none -v "$KBIN:/opt/kaidoku/bin:ro" -v "$KCORES:/cores:ro" "$@"; }
try() { # 名前 バイナリ コア dlv のコマンド（改行区切り） docker の追加の引数...
  local name=$1 bin=$2 core=$3 cmds=$4; shift 4
  local dlv=$DLV; [ "$bin" = etcd ] && dlv=$DLV124
  box "$@" kaidoku-box:exp sh -c "printf '%b' \"\$0\" | $dlv core /opt/kaidoku/bin/$bin /cores/$core --allow-non-terminal-interactive=true 2>&1" "$cmds" \
    | sed 's/\x1b\[[0-9;]*m//g' | grep -vE '^Type .help|^\(dlv\) $' > "$out/$name.txt"
  local ok=no; grep -qE '^ *(=>)? +[0-9]+:' "$out/$name.txt" && ok=yes
  local err; err=$(grep -m1 -oE 'open [^:]*: no such file or directory|could not find.*' "$out/$name.txt")
  echo "{\"case\":\"$name\",\"source_shown\":\"$ok\",\"error\":\"$err\"}" | tee -a "$out/summary.jsonl"
}
: > "$out/summary.jsonl"
# 1. 同じ /src を渡す。k8s は vendor を使うので、依存も /src の下にある
try kcm-src-same kube-controller-manager "$kcm" "list $K\nexit\n" -v "$KSRC:/src:ro"
# 2. /src を渡さない
try kcm-src-missing kube-controller-manager "$kcm" "list $K\nexit\n"
# 3. 別の場所に置いて substitute-path で直す
try kcm-src-moved kube-controller-manager "$kcm" "config substitute-path /src /work/src\nlist $K\nexit\n" -v "$KSRC:/work/src:ro"
# 4. 標準ライブラリ: 送る側の箱に Go がない
try kcm-goroot-missing kube-controller-manager "$kcm" "list runtime.gopark\nexit\n" -v "$KSRC:/src:ro"
# 5. 標準ライブラリ: ビルドに使った版の GOROOT を版ごとの場所に置き、substitute-path で直す（etcd は Go 1.24、k8s は Go 1.26 で、どちらも /usr/local/go でビルドした）
try kcm-goroot-versioned kube-controller-manager "$kcm" "config substitute-path /usr/local/go /opt/go/1.26.2\nlist runtime.gopark\nexit\n" -v "$KGOROOT/1.26.2:/opt/go/1.26.2:ro"
# 6. モジュールのキャッシュ: etcd は vendor を使わないので、依存は /go/pkg/mod の下にある
try etcd-modcache-missing etcd "$etcd" "list $B\nexit\n" -v "$KSRC:/src:ro"
try etcd-modcache-same etcd "$etcd" "list $B\nexit\n" -v "$KSRC:/src:ro" -v kaidoku-gomod:/go/pkg/mod:ro
