# #322 の実験用の代わりの Dockerfile（リポジトリの Dockerfile の apt の段はこの環境の網では通らないため）。
# 違い: 土台は debian ではなく golang の公式イメージ（git、make、gcc、bash、ca-certificates を含む）から Go を外したもの。
# tini と mise は公式のリリースのバイナリ。component に gdb がない（スナップショットは試さない）。網の代理の CA を足す。
FROM mirror.gcr.io/library/golang:1.27.4-trixie AS base
RUN rm -rf /usr/local/go /go
ENV PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin GOPATH=/root/go GOTOOLCHAIN=auto
COPY proxy-ca.crt /usr/local/share/ca-certificates/proxy-ca.crt
RUN update-ca-certificates >/dev/null
COPY tini /usr/bin/tini
COPY kaidoku-dev /usr/local/bin/kaidoku-dev
ENTRYPOINT ["/usr/bin/tini", "--"]

FROM base AS backend

FROM base AS build
COPY mise /usr/local/bin/mise
ENV MISE_DATA_DIR=/srv/kaidoku/mise MISE_CACHE_DIR=/srv/kaidoku/mise/cache

FROM base AS component
