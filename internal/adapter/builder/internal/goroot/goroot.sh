# 引数: 専用の GOROOT の場所、-installsuffix の値（なければ空）、動かすコマンド。
set -eu
goroot=$1
suffix=$2
shift 2
# 共有の Go は、go コマンドの場所から求める。公式の配布物の Go 1.8 以前は、環境変数 GOROOT がないと、置いた場所によらず
# /usr/local/go を GOROOT とみなす。go コマンドがインストール先のものでなければ（別のコマンドで包んだものなど）、go に聞く。
command=$(readlink -f "$(command -v go)")
shared=${command%/bin/go}
[ -e "$shared/VERSION" ] || shared=$(go env GOROOT)
# 違うバージョンの標準ライブラリを混ぜないように、始める前に確かめる。
if [ "$(go version | cut -d ' ' -f 3)" != "$(head -n 1 "$shared/VERSION")" ]; then
  echo "$shared is not the Go in PATH ($(go version))" >&2
  exit 1
fi
platform=$(go env GOOS)_$(go env GOARCH)
# ready は、用意が終わったあとに、使った Go と用意したものを書くファイル。途中で止まったものは、次に始めから作り直す。
ready=$goroot/kaidoku-ready
prepared="$shared $platform $suffix"
if [ "$(cat "$ready" 2>/dev/null)" != "$prepared" ]; then
  echo "preparing the standard library for this source in $goroot" >&2
  # 中身はシンボリックリンクと、ここでビルドしたものだけなので、消しても共有の Go は変わらない。消している途中で止まっても
  # 用意済みとみなさないように、ready を先に消す。
  rm -f "$ready"
  rm -rf "$goroot"
  mkdir -p "$goroot/pkg"
  for entry in "$shared"/*; do
    [ "${entry##*/}" = pkg ] || ln -s "$entry" "$goroot/"
  done
  # 標準ライブラリのアーカイブ（pkg/linux_arm64 など）は共有のものを使わない。使うのはコンパイラなど（tool）とヘッダー（include）だけ。
  for entry in tool include; do
    ln -s "$shared/pkg/$entry" "$goroot/pkg/"
  done
  (
    export GOROOT="$goroot" CGO_ENABLED=0
    go install std
    [ -z "$suffix" ] || go install -installsuffix "$suffix" std
  )
  printf '%s\n' "$prepared" >"$ready"
fi
export GOROOT="$goroot" PATH="$goroot/bin:$PATH"
exec "$@"
