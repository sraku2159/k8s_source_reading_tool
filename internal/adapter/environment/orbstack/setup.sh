#!/bin/sh
# マシンの土台を用意する。Environment.Create が、マシンを作ったあとで root で実行する（標準入力から読ませる）。
#
#   sh -s -- <ID>
#
# ID はこのスクリプトの内容のハッシュ。済んだら /var/lib/kaidoku-dev/setup-<ID> を置き、次からは何もしない。
# スクリプトを変えると ID が変わり、もう一度実行する。
#
# 入れるものは、どのツールの版にもよらない土台だけにする。
# - OS のパッケージ: ソースの取得（git）、Kubernetes のビルド（make）、mise の取得（curl、ca-certificates）。
#   版は OS の版で決まる（docs/decisions/0005 の「決めたこと」の4。MachineSpec.Distro に OS の版を書く）。
#   C コンパイラ（gcc）は入れない。Kubernetes の make はコントロールプレーンのバイナリを CGO_ENABLED=0 でビルドし
#   （v1.36.0 の hack/lib/golang.sh の KUBE_STATIC_BINARIES と kube::golang::build_binaries_for_platform）、
#   etcd も CGO_ENABLED=0 でビルドする（docs/experiments/0008-etcd-debug-build.md）。それ以外の Go のビルド
#   （mise の go バックエンドでの Delve の導入など）も、C コンパイラがなければ go が cgo を使わずにビルドする
#   （https://go.dev/doc/go1.20#cgo）。入れるものを増やすと Create が遅くなり、契約テストの時間の上限（2分）に
#   近づくので、要るものだけにする。
# - mise: domain.Tool.InstallCommand と BackendSpec.Start が使う。版とチェックサムをここで固定し、
#   GitHub のリリースから取って sha256 を確かめてから /usr/local/bin に置く（マシンのどのユーザーの PATH にも載る）。
# Go や Delve などのツールは入れない。用意の定義（domain.ProvisionDefinition）の Tools を、Provisioner が mise で入れる。
set -eu

id="$1"
marker="/var/lib/kaidoku-dev/setup-$id"
if [ -f "$marker" ]; then
	exit 0
fi

export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
apt-get install -y -qq --no-install-recommends \
	ca-certificates curl git make >/dev/null

# mise の版と、リリースの SHASUMS256.txt にあるチェックサム（https://github.com/jdx/mise/releases/tag/v2026.12.6）。
mise_version=2026.12.6
case "$(uname -m)" in
aarch64 | arm64)
	mise_arch=arm64
	mise_sha256=b9feb492d97f0005cb26c6f3be4a7f217cd14937be6d3eae1214254e1cf2a8b6
	;;
x86_64 | amd64)
	mise_arch=x64
	mise_sha256=073b574ef96a105ce36b0a7cfd714f5f2030b4da6639a5189e08cf95d32377a8
	;;
*)
	echo "setup: unsupported architecture $(uname -m)" >&2
	exit 1
	;;
esac
if ! /usr/local/bin/mise --version 2>/dev/null | grep -q "^$mise_version "; then
	tmp="$(mktemp -d)"
	trap 'rm -rf "$tmp"' EXIT
	archive="mise-v$mise_version-linux-$mise_arch.tar.gz"
	curl -fsSL -o "$tmp/$archive" "https://github.com/jdx/mise/releases/download/v$mise_version/$archive"
	echo "$mise_sha256  $tmp/$archive" | sha256sum -c - >/dev/null
	tar -xzf "$tmp/$archive" -C "$tmp"
	install -m 0755 "$tmp/mise/bin/mise" /usr/local/bin/mise
fi
/usr/local/bin/mise --version

mkdir -p "$(dirname "$marker")"
touch "$marker"
