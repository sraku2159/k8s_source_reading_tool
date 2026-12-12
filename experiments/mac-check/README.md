# Mac（Apple Silicon、OrbStack）で確かめる手順

[#122](https://github.com/sraku2159/k8s_source_reading_tool/issues/122)（Mac で eBPF の記録とスナップショットが動くか）、[実験 0011](../../docs/experiments/0011-container-tracing.md)（#125、箱の中の権限）、[実験 0012](../../docs/experiments/0012-all-frames.md)（すべてのフレーム）のうち、Mac が要る項目を、上から順にコピーして貼るだけで動かせるようにまとめた手順です。

- 所要時間: 30分ほど（ビルド10分、権限の比較10分、残り10分）。
- この手順は Mac では試していません。ここの Linux（x86_64）の VM で、同じコマンドを動かして確かめました。「見込み」と書いた結果は、その VM の値と下調べからの見込みです。
- 1つの手順が失敗しても、次の手順へ進んでかまいません。失敗した出力も、結果として残します。
- 結果は `experiments/mac-check/results/` にまとまります。最後に、ブランチに push して Claude Duet で知らせます（[手順 9](#9-結果を送る)）。

## 0. 前提を確かめる

ターミナルを開いて、次を貼ります。

```sh
uname -m
docker context show
docker version --format '{{.Server.Os}}/{{.Server.Arch}}'
go version
python3 --version
```

見込み: `arm64`、`orbstack`、`linux/arm64`、Go 1.21 以降（ビルドのときに 1.26 が自動で入ります）、Python 3。

- `docker context show` が `orbstack` でないときは、OrbStack を起動して `docker context use orbstack` を貼ります。
- Go がないときは `brew install go` で入れます。

## 1. 最新を取り、場所を決める

リポジトリの置き場所に合わせて、1行目の `~/k8s_source_reading_tool` を書き換えてください。

```sh
cd ~/k8s_source_reading_tool
git checkout main && git pull
export R=$PWD/experiments/mac-check/results
export KBIN=$HOME/kaidoku-exp/bin KSECRETS=$HOME/kaidoku-exp/secrets
mkdir -p $R $KBIN $KSECRETS
{ uname -m; sw_vers; docker context show; docker version --format '{{.Server.Os}}/{{.Server.Arch}} {{.Server.Version}}'; go version; } > $R/env.txt 2>&1
cat $R/env.txt
```

`KBIN` と `KSECRETS` はリポジトリの外です。`KSECRETS` に置く鍵は結果に入りません。

## 2. 道具を linux/arm64 でビルドする

```sh
cd experiments/container-tracing
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -o $KBIN/ ./cmd/boxagent ./cmd/probecheck
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -gcflags='all=-N -l' -o $KBIN/spin ./cmd/spin
env -u GOBIN GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go install github.com/go-delve/delve/cmd/dlv@v1.27.2
cp $(go env GOPATH)/bin/linux_arm64/dlv $KBIN/dlv
docker build -t kaidoku-box:exp .
head -c 32 /dev/urandom | base64 > $KSECRETS/agent-token
(cd $KBIN && file boxagent probecheck spin dlv) | tee $R/build.txt
```

見込み: 4つとも `ELF 64-bit LSB executable, ARM aarch64`。`docker build` は最後に `naming to docker.io/library/kaidoku-box:exp` のように出て終わります。

## 3. VM の様子を見る

OrbStack の Linux の VM のカーネルが、uprobe と BPF に使えるかを見ます。

```sh
docker run --rm --privileged kaidoku-box:exp sh -c '
  echo "kernel: $(uname -r)"
  echo "btf: $(ls /sys/kernel/btf/vmlinux 2>&1)"
  echo "yama: $(cat /proc/sys/kernel/yama/ptrace_scope 2>&1)"
  echo "uprobe_pmu: $(cat /sys/bus/event_source/devices/uprobe/type 2>&1)"
  echo "tracefs: $(ls -d /sys/kernel/tracing/uprobe_events 2>&1 || true)"
  mount | grep -E "tracefs|debugfs"' | tee $R/vm.txt
```

見込み: `btf` が `/sys/kernel/btf/vmlinux`、`uprobe_pmu` が数字。

- `uprobe_pmu` が `No such file` のときは、このカーネルでは eBPF の uprobe が付きません。そのときも、残りの手順は進めます。
- `kernel` の版は、手順 4 の見込みを決めます。

## 4. 箱の中の権限を比べる（#125）

権限の組み合わせ11通りごとに、箱を立てて、eBPF の uprobe、Delve の取り付け、gcore、`dlv core`、Delve の `dump` を試します。10分ほどかかります。

```sh
python3 matrix.py $R/permissions
```

1つの組み合わせが終わるたびに、`default {'ebpf': False, 'delve_attach': True, ...}` のような1行が出ます。

見込み（[0011](../../docs/experiments/0011-container-tracing.md) の Linux の結果から）:

- 手順 3 のカーネルが 6.16 以上なら、eBPF は `sys_admin`、`privileged`、`tracefs_bpf_perfmon` で `True`、`bpf_perfmon` で `False`。6.15 以下なら `bpf_perfmon` でも `True`。
- 手順 3 の `yama` が 1 以上なら、Delve は `default` で `False`、`ptrace` で `True`。0 か「なし」なら `default` でも `True`。
- gcore と `dlv core` は、Delve と同じ組み合わせで `True`。
- `tracefs_` の3つは、手順 3 で `tracefs` が見つからないときは失敗します。そのまま残します。

1行目から先に進まず止まったときは、macOS から箱の IP に届いていません。Ctrl-C で止めて、次を貼ります。箱の中から同じ比べを動かします（この代わりの道は試していません）。

```sh
docker run --rm -it --network host -v $PWD:/w -v $KBIN:$KBIN -v $KSECRETS:$KSECRETS -v /var/run/docker.sock:/var/run/docker.sock -w /w \
  -e KBIN -e KSECRETS -e R kaidoku-box:exp sh -c 'apt-get update -q && apt-get install -y -q docker.io >/dev/null && python3 matrix.py $R/permissions'
```

## 5. 引数とフレームを読む（#122、0012）

arm64 で、uprobe の当たった関数の最初の引数のレジスタ（arm64 は X0）を読めるかと、フレームポインタで呼び出し元をたどれるかを確かめます。対象の `main.tick(it *item)` は 10 ミリ秒ごとに呼ばれ、`it.Gen` に呼ばれた回数を入れます。

```sh
docker run --rm --privileged -v $KBIN:/opt/kaidoku/bin:ro kaidoku-box:exp sh -c '
  /opt/kaidoku/bin/spin >/dev/null & sleep 2
  /opt/kaidoku/bin/probecheck -bin /opt/kaidoku/bin/spin -sym main.tick -dur 2s -regs' | tee $R/regs.json
```

見込み（ここの x86_64 の VM の値）:

- `"arch":"arm64"`、`hits` が 200 前後、`error` がない。
- `regs.arg0_gen` が 300〜450 くらい（spin が起きてから約4秒の間に呼ばれた回数。ここの VM では 391）。0 や、とても大きい数なら、引数のレジスタを読み違えています。
- `regs.frames` が `["main.tick","main.main","runtime.main","runtime.goexit..."]`、`fp_chain_reaches_goexit` が `true`。

`frames` が `main.tick` と `main.main` で止まるときは、arm64 でのフレームのたどり方が amd64 と違います。そのまま結果を残してください。0012 の記録の道具（`experiments/all-frames/framerec`）は amd64 のレジスタを読むので、arm64 で全フレームの値を読むには、この結果をもとに作り直す必要があります。この手順では framerec を動かしません。

## 6. 1回あたりの負荷を測る（#122）

`main.tick` を休まず呼び続け、3秒目から3秒間だけ uprobe を付けます。

```sh
docker run --rm --privileged -v $KBIN:/opt/kaidoku/bin:ro kaidoku-box:exp sh -c '
  /opt/kaidoku/bin/spin bench 8 > /tmp/bench & sleep 3
  /opt/kaidoku/bin/probecheck -bin /opt/kaidoku/bin/spin -sym main.tick -dur 3s > /dev/null
  wait; cat /tmp/bench' | tee $R/cost.jsonl
```

8行出ます。見込み: 0〜2秒目と6〜7秒目は数ナノ秒、4〜5秒目は数百ナノ秒。ここの x86_64 の VM では、2.6 ナノ秒と 375 ナノ秒でした。3秒目は付ける途中なので、間の値になります。

## 7. 止めてコアダンプを取り、`dlv core` で読む（#122）

```sh
docker run --rm --privileged -v $KBIN:/opt/kaidoku/bin:ro --tmpfs /cores kaidoku-box:exp sh -c '
  /opt/kaidoku/bin/spin >/dev/null & p=$!; sleep 2
  kill -STOP $p; gcore -o /cores/spin $p; kill -CONT $p
  printf "print main.counter\ngoroutine 1 bt -full\nexit\n" | /opt/kaidoku/bin/dlv core /opt/kaidoku/bin/spin /cores/spin.$p --allow-non-terminal-interactive=true' > $R/core.txt 2>&1
tail -30 $R/core.txt
```

見込み:

- `Saved corefile /cores/spin.<番号>` が出る。
- `(dlv) ` の後に 200 前後の数（`main.counter`）。
- 呼び出しの段の一覧に `main.main` があり、その下に `it = (*main.item)(0x...)`。
- 最後の段が `runtime.goexit`（`asm_arm64.s`）。

## 8. 結果をまとめて見る

```sh
python3 ../mac-check/summary.py $R
```

手順 3〜7 の結果が、短い表になって出ます。

## 9. 結果を送る

結果をブランチに push します。鍵（`KSECRETS`）はリポジトリの外なので、入りません。ビルドに `-trimpath` を付けたので、結果のパスに Mac のユーザー名も入りません。

```sh
cd ../..
git checkout -b mac-check-results-$(date +%Y%m%d)
git add experiments/mac-check/results
git commit -m "Mac（OrbStack）で確かめた結果"
git push -u origin HEAD
```

push したら、Claude Duet で「Mac の結果を push した」と送ってください。Claude が結果を読み、#122、0011、0012 の記録に足します。

push できないときは、手順 8 の出力をそのまま Claude Duet に貼ってください。

## 片付け

```sh
docker ps -a --filter name=kexp- -q | xargs -r docker rm -f
docker rmi kaidoku-box:exp
rm -rf $HOME/kaidoku-exp
```

## この手順に入れていないこと

- 0012 の、すべてのフレームの引数とローカル変数を eBPF で読むこと。記録の道具が amd64 のレジスタを読むので、arm64 では、手順 5 の結果を見てから作り直す。
- クラスタを箱に分けて、まとめてコアダンプを取ること（0011 のスナップショット）。ビルドを入れて30分ほどかかる。手順は [container-tracing の README](../container-tracing/README.md#mac-で確かめる手順orbstackapple-silicon) の最後の項目。
