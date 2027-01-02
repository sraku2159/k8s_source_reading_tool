# syntax=docker/dockerfile:1
#
# コンテナのイメージ（docs/decisions/0013-container-images.md の「決めたこと」）。
# 1つの Dockerfile に、共通の土台のステージ（kaidoku-dev を中でビルドして入れる）と、その上の役割ごとのステージを置く。
#   - build:     ビルドのコンテナ。mise、git、make、gcc。Go は mise が共有ボリューム（/srv/kaidoku/mise）に入れる。
#   - backend:   バックエンドのコンテナ。kaidoku-dev、git（ソースの取得と行の履歴）、gopls と mise（定義と実装と呼び出し元。
#                参照先の Go は、ビルドのコンテナが共有ボリュームに入れたものを mise で引く。#389）。
#   - component: コンポーネントのコンテナ（4つのコンテナで1つ）。gdb（gcore でスナップショットのダンプを取る）。Delve は入れず、
#                ビルドのコンテナが共有ボリュームに入れたものを使う（0015）。
# 作るのは起動のコマンド（kaidoku-dev up）で、`docker build --target <ステージ>` でステージごとに作る。
# どのステージも、起動のコマンドは構成の定義（cmd/kaidoku-dev/phase1.go の boxCommand）が渡す。
#
# バージョンは mise.toml と合わせる。

ARG GO_VERSION=1.27.4
ARG NODE_VERSION=26.13.1
ARG MISE_VERSION=2026.11.14
ARG DEBIAN=trixie
# gopls のバージョン（docs/experiments/0006 で測ったバージョン）。ビルドには Go 1.27 以上が要る。
ARG GOPLS_VERSION=v0.24.0

# UI をビルドする。出力は internal/adapter/httpapi/web/dist で、kaidoku-dev が go:embed する。
FROM node:${NODE_VERSION}-${DEBIAN}-slim AS ui
WORKDIR /src/ui
COPY ui/package.json ui/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci
COPY ui/ ./
COPY internal/adapter/httpapi/web/ /src/internal/adapter/httpapi/web/
RUN npm run build

# kaidoku-dev を linux 向けにビルドする（決めたことの1、案A）。モジュールとビルドのキャッシュは BuildKit に置く。
FROM golang:${GO_VERSION}-${DEBIAN} AS kaidoku
WORKDIR /src
ENV GOTOOLCHAIN=local CGO_ENABLED=0
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
COPY --from=ui /src/internal/adapter/httpapi/web/dist/ internal/adapter/httpapi/web/dist/
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath -o /out/kaidoku-dev ./cmd/kaidoku-dev

# gopls をビルドする。gopls は参照先を PATH の go コマンドで読むので、ここの Go とは別に参照先の Go を渡す（#389）。
FROM golang:${GO_VERSION}-${DEBIAN} AS gopls
ARG GOPLS_VERSION
ENV GOTOOLCHAIN=local CGO_ENABLED=0
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    GOBIN=/out go install golang.org/x/tools/gopls@${GOPLS_VERSION}

FROM jdxcode/mise:${MISE_VERSION} AS mise

# 共通の土台。tini を PID 1 にして、エージェントが動かしたプロセスの孫が残っても回収する。
FROM debian:${DEBIAN}-slim AS base
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates tini \
    && rm -rf /var/lib/apt/lists/*
COPY --from=kaidoku /out/kaidoku-dev /usr/local/bin/kaidoku-dev
ENTRYPOINT ["/usr/bin/tini", "--"]

# git は、ソースの取得（sourcefetcher=git）と行の履歴（lineinfosource=git）がバックエンドのコンテナで呼ぶ。
# gopls は定義と実装と呼び出し元（codenavigator=gopls）で動かし、参照先の Go は共有ボリュームの mise から引く（#389）。
# 参照先の Go が gopls の受け付けないほど古いとき（Go 1.20 以前）は、gopls をビルドした Go で読む（#805）。
FROM base AS backend
RUN apt-get update \
    && apt-get install -y --no-install-recommends git \
    && rm -rf /var/lib/apt/lists/*
COPY --from=gopls /out/gopls /usr/local/bin/gopls
COPY --from=gopls /usr/local/go /usr/local/go
ENV PATH=/usr/local/go/bin:$PATH
COPY --from=mise /usr/local/bin/mise /usr/local/bin/mise
ENV MISE_DATA_DIR=/srv/kaidoku/mise MISE_CACHE_DIR=/srv/kaidoku/mise/cache MISE_STATE_DIR=/srv/kaidoku/mise/state
# 外部のモジュールのソース（librarysource=golang と gopls）は、ビルドのコンテナが共有ボリュームに入れたものを読む。
ENV GOMODCACHE=/srv/kaidoku/gomodcache

FROM base AS build
RUN apt-get update \
    && apt-get install -y --no-install-recommends git make gcc libc6-dev bash rsync \
    && rm -rf /var/lib/apt/lists/*
COPY --from=mise /usr/local/bin/mise /usr/local/bin/mise
# Go などのツールは共有ボリュームに入れ、コンテナを作り直しても入れ直さない。mise は、入れている途中であることの記録を state に置く。
# これも共有ボリュームに置き、途中でコンテナが消えても、次に入れ直すようにする（置かないと、途中のものを入れ終えたとみなす。#963）。
ENV MISE_DATA_DIR=/srv/kaidoku/mise MISE_CACHE_DIR=/srv/kaidoku/mise/cache MISE_STATE_DIR=/srv/kaidoku/mise/state
# 外部のモジュールも共有ボリュームに入れる。バックエンドのコンテナが、そのソースを読む。
ENV GOMODCACHE=/srv/kaidoku/gomodcache

FROM base AS component
# iptables と nftables は、kube-proxy が規則を書くのに使う（kube-proxy のコンテナ、docs/decisions/0024-pod-sandbox-and-node-runtime.md）。
RUN apt-get update \
    && apt-get install -y --no-install-recommends gdb iptables nftables \
    && rm -rf /var/lib/apt/lists/*
