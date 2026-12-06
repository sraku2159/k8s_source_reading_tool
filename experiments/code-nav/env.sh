# 実験の環境を用意する。各スクリプトの先頭で source する。
# KAIDOKU_SRC を変えれば、ソースとツールの置き場所を変えられる。
KAIDOKU_SRC=${KAIDOKU_SRC:-$HOME/src/kaidoku}
GO126=${GO126:-$(mise where go@1.26.11 2>/dev/null)}
export PATH="$KAIDOKU_SRC/tools/bin:$GO126/bin:$PATH"
# mise がシェルに GOROOT を設定していると、go コマンドが 1.26 でも標準ライブラリは別の版を読む。
export GOROOT="$GO126"
export GOTOOLCHAIN=local
export GOBIN="$KAIDOKU_SRC/tools/bin"
export K8S=${K8S:-$KAIDOKU_SRC/kubernetes-v1.36.0}
