# Mac で kaidoku-dev up を通す手順

[#282](https://github.com/sraku2159/k8s_source_reading_tool/issues/282)、[#354](https://github.com/sraku2159/k8s_source_reading_tool/issues/354)。Mac（Apple Silicon、OrbStack）で、リポジトリの Dockerfile のまま `kaidoku-dev up` を打ち、フェーズ1の箱（コンポーネント4つ、ビルド、バックエンド）がそろってクラスタが起動するかを確かめます。箱と置き場を消して同じ定義から作り直し、同じ手順でまた起動するかも確かめます（要件の「クラスタの起動と設定の受入条件」の、コンテナが自動で作られる行と作り直す行）。上から順にコピーして貼るだけで動かせるようにまとめました。

- 所要時間: 1時間半ほど（初回のイメージのビルドと、手順 4a と 6c のクラスタのビルドが大半）。
- Mac では、実験 0019 の run1〜run3 で手順 0〜5a を通しました（[記録 0019](../../docs/experiments/0019-mac-apple-silicon.md)）。手順 5a の起動し直しと、手順 6〜6c の作り直しは #354 で足した手順で、Mac では初めてです。
- 同じターミナルで上から順に貼ってください。手順 1 の `R` と `KD`、手順 4a の `start_cluster` などは、そのシェルの中だけで使えます。
- 1つの手順が失敗しても、次の手順へ進んでかまいません。失敗した出力も結果として残します。
- 結果は `experiments/mac-up/results/run-<main のコミット>/` にまとまります。最後に push して Claude Duet で知らせます（[手順 7](#7-結果を送る)）。

## 0. 前提を確かめる

```sh
uname -m
docker context show
docker version --format '{{.Server.Os}}/{{.Server.Arch}}'
go version
```

見込み: `arm64`、`orbstack`、`linux/arm64`、Go 1.21 以降（ビルドのときに go.mod の版が自動で入ります）。

- `docker context show` が `orbstack` でないときは、OrbStack を起動して `docker context use orbstack` を貼ります。
- ほかに 8080 番を使っているものがあれば止めます（UI を `127.0.0.1:8080` に出します）。

## 1. 最新を取り、kaidoku-dev をビルドする

リポジトリの置き場所に合わせて、1行目の `~/k8s_source_reading_tool` を書き換えてください。

```sh
cd ~/k8s_source_reading_tool
git checkout main && git pull
export R=$PWD/experiments/mac-up/results/run-$(git rev-parse --short HEAD) KD=$HOME/kaidoku-up/kaidoku-dev
mkdir -p $R $(dirname $KD)
go build -trimpath -o $KD ./cmd/kaidoku-dev
{ uname -m; sw_vers; docker context show; docker version --format '{{.Server.Os}}/{{.Server.Arch}} {{.Server.Version}}'; go version; git rev-parse --short HEAD; } > $R/env.txt 2>&1
cat $R/env.txt
```

`kaidoku-dev` はリポジトリの外（`~/kaidoku-up`）に置きます。リポジトリの中に置くとコミットに混ざるためです。

## 2. up する

```sh
time $KD up 2>&1 | tee $R/up.txt
```

初回は、Dockerfile の段ごとに3つのイメージ（`kaidoku-dev-component:local`、`kaidoku-dev-build:local`、`kaidoku-dev-backend:local`）を作ってから、箱を用意します。

見込み: 最後の行が `UI: http://127.0.0.1:8080/`。

- `docker build` で止まったときは、どの段（`ui`、`kaidoku`、`base`、`build`、`component`）で止まったかが `up.txt` に残ります。そのまま手順 7 へ進んでかまいません。
- 認証局と鍵は、Mac の `~/Library/Application Support/kaidoku-dev/kubernetes`（Kubernetes）と `~/Library/Application Support/kaidoku-dev/agent`（エージェントの通信）に作り、次の `up` で使い回します。中身は結果に入れません。

## 3. 箱を見る

```sh
docker ps -a --filter name='^kaidoku-' --format '{{.Names}}\t{{.Status}}\t{{.Image}}' | sort | tee $R/boxes.txt
for c in $(docker ps -a --filter name='^kaidoku-' --format '{{.Names}}'); do docker logs --tail 30 $c > $R/log-$c.txt 2>&1; done
ls $R
```

見込み: 6行とも `Up`。コンポーネントの4つ（`kaidoku-etcd-0` など）が `kaidoku-dev-component:local`、`kaidoku-build` と `kaidoku-backend` がそれぞれのイメージ。

`Exited` の箱があれば、その箱の `log-*.txt` に理由が出ています。

## 4. UI と API を見る

ブラウザで <http://127.0.0.1:8080/> を開きます。続けて、API を直接たたきます。

```sh
curl -sS -H 'Content-Type: application/json' -d '{}' \
  http://127.0.0.1:8080/api/kaidoku.ui.v1.ClusterService/GetStatus | tee $R/status.json
```

見込み: 画面が開き、`status.json` に4つのコンポーネントが止まった状態（まだビルドしていないため）で並ぶ。バックエンドの箱が、ほかの箱のエージェントに mTLS でつながったことの確かめになります。

画面の見た目に気づいたことがあれば、Claude Duet に一言送ってください。

## 4a. クラスタを起動して Node を見る

main に #325、#326、#327 の直しが入っていることが前提です（入る前の版では起動の途中で止まります）。20分ほどかかります（Kubernetes と etcd のソースの取得と、4つのビルド）。Mac では実験 0019 の run2 と run3 で、4つとも起動しました。

クラスタの起動は手順 5a、6a、6c でも使うので、先に関数にします。`start_cluster 名前` は、起動を頼んでから4つが running になるまで20秒おきに状態を見て、最後にかかった秒数を出します。状態は `status-名前.json` に残ります。

```sh
start_cluster() {
  local t0=$(date +%s)
  curl -sS -H 'Content-Type: application/json' -d '{}' \
    http://127.0.0.1:8080/api/kaidoku.ui.v1.ClusterService/StartCluster; echo
  for i in $(seq 1 90); do
    curl -sS -H 'Content-Type: application/json' -d '{}' \
      http://127.0.0.1:8080/api/kaidoku.ui.v1.ClusterService/GetStatus > $R/status-$1.json
    echo "$(date +%T) $(grep -o '"state":"[a-z]*"' $R/status-$1.json | sort | uniq -c | tr -s ' \n' ' ')"
    [ "$(grep -o '"state":"running"' $R/status-$1.json | wc -l)" -eq 4 ] && break
    sleep 20
  done
  echo "elapsed $(( $(date +%s) - t0 )) s"
}
start_cluster start | tee $R/start.txt
docker logs --tail 50 kaidoku-backend > $R/log-backend-start.txt 2>&1
```

見込み: 最後から2行目が `4 "state":"running"`、最後の行がかかった秒数。UI の全体図でも4つが動いている表示になります。30分たっても running にならないときは、`log-backend-start.txt` に理由が出ています。そのまま次へ進んでかまいません。

続けて、Node と、Deployment を送ったときの Pod の割り当てを見ます。kube-apiserver は Mac に出していないので、admin の kubeconfig を箱から写し、kubectl のイメージを箱と同じネットワークで動かします。kubeconfig を写すところも、手順 6a と 6c で使うので関数にします。

```sh
kube_open() {
  K=$(mktemp -d)
  for f in admin.kubeconfig admin.crt admin.key; do docker cp kaidoku-backend:/var/lib/kaidoku/kube/$f $K/; done
}
kc() { docker run --rm --network kaidoku-kaidoku -v "$K:/var/lib/kaidoku/kube:ro" \
  -e KUBECONFIG=/var/lib/kaidoku/kube/admin.kubeconfig registry.k8s.io/kubectl:v1.36.0 "$@"; }
kube_open
kc get nodes 2>&1 | tee $R/nodes.txt
for i in 1 2; do kc -n kube-node-lease get lease kaidoku-node-0 -o jsonpath='{.spec.renewTime}{"\n"}'; sleep 10; done 2>&1 | tee $R/lease.txt
curl -sS -H 'Content-Type: application/json' -d @experiments/phase1-cluster-e2e/deployment.json \
  http://127.0.0.1:8080/api/kaidoku.ui.v1.ObjectService/SubmitObject | tee $R/submit.json; echo
sleep 30
kc get pods -o wide 2>&1 | tee $R/pods.txt
rm -rf "$K"
```

見込み:

- `nodes.txt`: `kaidoku-node-0` が `Ready`。
- `lease.txt`: 2行の時刻が10秒ほど離れている。
- `submit.json`: Deployment の `uid` が返る。
- `pods.txt`: `hello-` で始まる Pod が3つ、どれも NODE が `kaidoku-node-0` で `Pending`（kubelet がいないので動きはしません）。

ブラウザでトレースのページを開くと、送信したときの記録が1つ増えています。`submit.json` が `no tracefs` などの記録の開始の誤りなら、eBPF の権限の問題です。結果に残して次へ進んでください。

## 4b. 記録しても VM が落ちないか（#360）

#360 の直しが main に入っていることが前提です。入る前の版で 4a の送信をすると、4つの箱が tracefs に同じ名前の uprobe を作り、OrbStack の VM ごとカーネルパニックで止まります（同じ VM のほかのコンテナも止まります）。直したあとの版では、uprobe の名前に箱ごとに違う印が入り、重なりません。

確かめると、直っていなければ VM が落ちます。流すかどうかは先に決めてください。

4a の送信（`SubmitObject`）の直後、記録が続いているうちに、tracefs の uprobe の名前を集めます。tracefs は VM のカーネルに1つで、どの箱から見ても同じなので、1つの箱から読みます。

```sh
docker exec kaidoku-etcd-0 cat /sys/kernel/tracing/uprobe_events | awk '{print $1}' | sort | tee $R/uprobe-names.txt \
  | awk -F/ '{print $1}' | uniq -c | tee $R/uprobe-groups.txt
docker ps --format '{{.Names}}' | sort > $R/alive-after-submit.txt
```

見込み:

- `submit.json` が `Empty reply from server` ではなく、Deployment の `uid` を返す。
- `uprobe-groups.txt`: `p:kaidoku_<16桁の16進数>` のグループが、記録している箱の数（最大4つ）だけ別々に並ぶ。`p:kaidoku_2` のような数字だけのグループ（直す前の名前）はない。ほかの道具の `kaidoku_probecheck` などが混じることはある。
- `alive-after-submit.txt`: kaidoku の箱と、同じ VM のほかのコンテナが残っている。

記録が終わっていて名前が出なかったときは、`uprobe-names.txt` が空になります。そのときも、VM が止まらずに `submit.json` が返っていれば確かめられています。

## 5. 2回目の up

#443 の直しが main に入っていることが前提です。クラスタが手順 4a で running のまま打ちます。

```sh
docker ps --filter name='^kaidoku-' --format '{{.Names}}\t{{.CreatedAt}}' | sort > $R/created-before.txt
for c in $(docker ps --filter name='^kaidoku-' --format '{{.Names}}' | sort); do echo "$c $(docker inspect -f '{{.State.StartedAt}}' $c)"; done > $R/started-before.txt
(cd "$HOME/Library/Application Support/kaidoku-dev/agent/kaidoku" && stat -f '%Sp %m %N' *) > $R/agent-ca-before.txt
time $KD up 2>&1 | tee $R/up2.txt
docker ps --filter name='^kaidoku-' --format '{{.Names}}\t{{.CreatedAt}}' | sort > $R/created-after.txt
for c in $(docker ps --filter name='^kaidoku-' --format '{{.Names}}' | sort); do echo "$c $(docker inspect -f '{{.State.StartedAt}}' $c)"; done > $R/started-after.txt
(cd "$HOME/Library/Application Support/kaidoku-dev/agent/kaidoku" && stat -f '%Sp %m %N' *) > $R/agent-ca-after.txt
diff $R/created-before.txt $R/created-after.txt && echo "作り直していない"
diff $R/started-before.txt $R/started-after.txt && echo "起動し直していない"
diff $R/agent-ca-before.txt $R/agent-ca-after.txt && echo "認証局と証明書を使い回した"
curl -sS -H 'Content-Type: application/json' -d '{}' \
  http://127.0.0.1:8080/api/kaidoku.ui.v1.ClusterService/GetStatus > $R/status-after-up2.json
grep -o '"state":"[a-z]*"' $R/status-after-up2.json | sort | uniq -c
```

見込み: イメージのビルドはキャッシュで数十秒。`作り直していない`、`起動し直していない`、`認証局と証明書を使い回した` の3つが出て、4つのコンポーネントは running のまま（`"state":"running"` が4）。`agent-ca-before.txt` のファイルはどれも `-rw-------`（0600）。ファイルの名前と更新の時刻だけを残し、持ち主（ユーザー名）と中身は結果に入れません。

#443 の直しより前に作った箱は、作ったときの証明書と鍵のハッシュをラベルに持っていないので、直しのあとの最初の `up` で一度だけ作り直されます。そのときは `作り直していない` が出ません。もう一度この手順を流してください。

## 5a. エージェントが落ちたら箱が起き上がるか

箱はエージェントが異常で終わったときだけ起き上がります（判断の記録 0018）。

```sh
docker inspect -f '{{.HostConfig.RestartPolicy.Name}} {{.RestartCount}}' kaidoku-etcd-0 | tee $R/restart-before.txt
# PID 1（tini）の子がエージェント。イメージに pgrep がないので /proc から子を読む
docker exec kaidoku-etcd-0 sh -c 'kill -KILL $(cat /proc/1/task/1/children)'
sleep 10
docker inspect -f '{{.HostConfig.RestartPolicy.Name}} {{.RestartCount}} {{.State.Status}}' kaidoku-etcd-0 | tee $R/restart-after.txt
```

見込み: 前が `on-failure 0`、後が `on-failure 1 running`。

起き上がったエージェントはコンポーネントを動かしていないので、etcd は止まっています。クラスタをもう一度起動し、etcd がビルドし直さずに動くかを見ます（エージェントは最後に成功したビルドを箱の置き場に覚えています、#385）。

```sh
curl -sS -H 'Content-Type: application/json' -d '{}' \
  http://127.0.0.1:8080/api/kaidoku.ui.v1.ClusterService/GetStatus > $R/status-after-restart.json
start_cluster restart | tee $R/start-restart.txt
docker logs --tail 50 kaidoku-backend > $R/log-backend-restart.txt 2>&1
```

見込み: `status-after-restart.json` で etcd のビルドの状態が `none` ではない。`start-restart.txt` の最後から2行目が `4 "state":"running"` で、ビルドがないぶん数十秒で終わる。

## 6. 置き場を残して down する

`down` だけなら箱とネットワークを消し、置き場（ソース、ビルドの出力、箱ごとのデータ）は残して次の `up` で使います（判断の記録 0014 の 2026-12-13 の追記）。

```sh
$KD down 2>&1 | tee $R/down-keep.txt
{ docker ps -a --filter name='^kaidoku-' -q | wc -l; docker volume ls --filter name='^kaidoku-' --format '{{.Name}}' | sort; } | tee $R/after-down-keep.txt
```

見込み: 1行目が `0`（箱がない）。続く行に、`kaidoku-` で始まる置き場（共有の置き場と、箱ごとのデータの置き場）が残っている。

## 6a. 同じ定義から up し、クラスタを起動する（置き場あり）

```sh
time $KD up 2>&1 | tee $R/up-keep.txt
start_cluster keep | tee $R/start-keep.txt
docker logs --tail 50 kaidoku-backend > $R/log-backend-keep.txt 2>&1
kube_open
{ kc get nodes; kc get deploy,pods -o wide; } 2>&1 | tee $R/kube-keep.txt
rm -rf "$K"
```

見込み:

- `up-keep.txt`: 6つの箱がそろい、最後の行が `UI: http://127.0.0.1:8080/`。
- `start-keep.txt`: 4つが running。ソースは置き場に残っているので取り直さない。ビルドを省くかを決める前の計画はバックエンドの箱のメモリにしかないので、4つともビルドは走る。Kubernetes の `make` は Go のビルドのキャッシュをソースの中（共有の置き場）に置くので、数十秒で終わる見込み（`b205d7c` では60秒、[実験 0021](../../docs/experiments/0021-mac-up-repo-dockerfile.md)）。
- `kube-keep.txt`: `kaidoku-node-0` が `Ready`。etcd のデータが残っているので、手順 4a の Deployment `hello` と Pod 3つが残っている。

## 6b. 置き場ごと down する

```sh
$KD down -data 2>&1 | tee $R/down.txt
{ docker ps -a --filter name='^kaidoku-' -q | wc -l; docker volume ls --filter name='^kaidoku-' -q; docker network ls --filter name='^kaidoku-' -q; ls "$HOME/Library/Application Support/kaidoku-dev/kubernetes" | wc -l; } | tee $R/after-down.txt
```

見込み: 1行目が `0`、置き場とネットワークの行がなく、最後の行（残した認証局のファイルの数）が 1 以上。

## 6c. 同じ定義から作り直し、同じ手順で起動する（置き場なし）

要件の「作ったコンテナと保存したデータを削除し、同じ定義から作り直す」の確かめです。手順 2、4a と同じ手順で、前と同じ構成になり、クラスタが起動するかを見ます。ソースの取得からやり直すので、20分ほどかかります。

```sh
time $KD up 2>&1 | tee $R/up-recreate.txt
docker ps -a --filter name='^kaidoku-' --format '{{.Names}}\t{{.Status}}\t{{.Image}}' | sort | tee $R/boxes-recreate.txt
diff <(cut -f1,3 $R/boxes.txt) <(cut -f1,3 $R/boxes-recreate.txt) && echo "前と同じ構成"
start_cluster recreate | tee $R/start-recreate.txt
docker logs --tail 50 kaidoku-backend > $R/log-backend-recreate.txt 2>&1
kube_open
{ kc get nodes; kc get deploy,pods -o wide; } 2>&1 | tee $R/kube-recreate.txt
rm -rf "$K"
```

見込み:

- `boxes-recreate.txt`: 6行とも `Up`。`前と同じ構成` と出る（箱の名前とイメージが手順 3 と同じ）。
- `start-recreate.txt`: 最後から2行目が `4 "state":"running"`、最後の行がかかった秒数（手順 4a の `start.txt` と比べます）。
- `kube-recreate.txt`: `kaidoku-node-0` が `Ready`。Deployment と Pod はない（`No resources found`）。

最後に片付けます。

```sh
$KD down -data 2>&1 | tee $R/down-final.txt
```

## 7. 結果を送る

```sh
git checkout -b mac-up-results-$(date +%Y%m%d)
git add experiments/mac-up/results
git commit -m "Mac（OrbStack）で up を試した結果"
git push -u origin HEAD
```

push したら、Claude Duet で「Mac の up の結果を push した」と送ってください。Claude が結果を読んで、直すところを直します。

push できないときは、手順 2 の `up.txt` の最後の30行ほどを Claude Duet に貼ってください。

## 片付け

```sh
$KD down -data
docker rmi kaidoku-dev-component:local kaidoku-dev-build:local kaidoku-dev-backend:local
rm -rf $HOME/kaidoku-up
```

認証局も消すときは、`rm -rf "$HOME/Library/Application Support/kaidoku-dev"` を足します。次の up で作り直します。

## この手順に入れていないこと

- eBPF での追跡とスナップショット。権限と arm64 での読み方は [mac-check](../mac-check/README.md) で確かめます。
