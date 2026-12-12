# 実験で使うパスと版。各スクリプトが source する。
# ETCD_SRC: etcd のソース（リポジトリの外に置く）。ETCD_OUT: ビルドの出力先。DLV: Delve のバイナリ。
: "${KAIDOKU_SRC:=$HOME/src/kaidoku}"
: "${ETCD_VERSION:=v3.6.8}"
: "${ETCD_SRC:=$KAIDOKU_SRC/etcd-$ETCD_VERSION}"
: "${ETCD_OUT:=$KAIDOKU_SRC/etcd-out/$ETCD_VERSION}"
# etcd の参照先の .go-version の Go を使う（Go のツールチェーンの自動取得を使う）。
if [ -f "$ETCD_SRC/.go-version" ]; then
  GOTOOLCHAIN="go$(cat "$ETCD_SRC/.go-version")"
  export GOTOOLCHAIN
fi
# Delve は、ビルドした Go の版に合う版を使う（install-tools.sh で入れる）。
# Delve 1.25.2 は Go 1.25 まで、1.27.2 は Go 1.25 以上に対応する。etcd v3.6.8 は Go 1.24.13、v3.7.0 は Go 1.26.5 でビルドする。
case "${GOTOOLCHAIN:-}" in
go1.24.* | go1.25.*) : "${DLV:=$KAIDOKU_SRC/tools/bin/dlv-v1.25.2}" ;;
*) : "${DLV:=$KAIDOKU_SRC/tools/bin/dlv-v1.27.2}" ;;
esac
