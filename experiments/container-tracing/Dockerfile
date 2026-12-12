# 実験用の箱のイメージ。バイナリはイメージに入れず、共有の置き場（/opt/kaidoku/bin）を読み取り専用で渡す。
# gdb は gcore のため、python3 は送る側（バックエンドの代役）のため。
FROM ubuntu:24.04
RUN apt-get update -q && DEBIAN_FRONTEND=noninteractive apt-get install -y -q --no-install-recommends gdb python3 ca-certificates procps curl \
  && rm -rf /var/lib/apt/lists/*
