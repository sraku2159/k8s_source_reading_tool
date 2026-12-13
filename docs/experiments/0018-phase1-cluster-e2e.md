# 0018 フェーズ1の箱でクラスタを起動する通し

- 関係する Issue: #322（#98、#325、#326、#327、#316）
- 状態: Linux の VM で試した（2026-12-13）。下の「この環境だけの回り道」の手作業を足したうえで、`kaidoku-dev up` の6つの箱で、ソースの取得、4つのビルド、起動まで通り、模擬の Node が Ready になった。Deployment を送ると Pod 3つが Node に割り当てられ、トレースは4つの箱をまたいで取れた。`down` のあと `up` で箱を作り直せた（その後のクラスタの起動は見ただけで results/ に記録なし）。リポジトリの Dockerfile と mise による Go の導入はこの VM では通っておらず、要件どおりの「自動で」の確認は Mac の手順（[experiments/mac-up](../../experiments/mac-up/)）に残る。
- 試した環境: 0016 と同じ VM（Firecracker、カーネル 6.18.44、x86_64、4 CPU、メモリ 15GB）、Docker 29.10.1。Kubernetes v1.36.0（Go 1.26.2）と etcd v3.6.8（Go 1.24.13）。kaidoku-dev は main（1356c66）に #325（PR #333）、#326（PR #335）、#327（PR #337）を合わせた版。手順と代わりの Dockerfile は [experiments/phase1-cluster-e2e](../../experiments/phase1-cluster-e2e/)。

箱の提供者（#239）、up と down（#279）、Kubernetes の認証局の配り方（0014）、Node の模擬（#316）はマージ済みだったが、箱をまたいでコンポーネントをビルドし起動するところは、まだどこでも動かしていなかった。#98 の受入条件「実行環境にコンテナを選び、クラスタを起動する」「作ったコンテナと保存したデータを削除し、同じ定義から作り直す」を、本物のコンテナのランタイムで確かめる。

## 比べる基準

- 6つの箱がそろい、バックエンドが各箱のエージェントに mTLS でつながるか。
- UI の API（`ClusterService/StartCluster`）で、ソースの取得、ビルドの箱でのビルド、コンポーネントの箱での起動が通るか。etcd と kube-apiserver が箱の名前で話せるか。
- 模擬の Node（kaidoku-node-0）が Ready になり、Lease が10秒ごとに進むか。
- Deployment を送ると、kube-scheduler が Pod を Node に割り当てるか（kubelet がいないので Pending のまま）。トレースが4つの箱をまたいで取れるか。
- `down` で箱、共有の置き場、ネットワークが消え、`up` から同じ手順で起動し直せるか。前のデータが残らないか。
- 外に出すポートと、箱ごとの権限が決めたとおりか。

## 実験の前に見つけた不具合

コードの読み合わせで、箱の構成でクラスタが起動しない原因を4つ見つけ、直してから試した。

| Issue | 何が起きるか | 直し |
| --- | --- | --- |
| #325 | 箱の中の process の実行環境が、ほかの箱の依存（kube-apiserver の箱から見た etcd など）を「動いていない」として Start を断る。kcm と scheduler の kubeconfig が自分の箱の `localhost:6443` を向く | 受け持つコンポーネントどうしの依存だけを確かめる。`-host kube-apiserver=<箱>` から kubeconfig の server を作る（PR #333） |
| #326 | バックエンドの箱に admin の kubeconfig がなく、起動の最後の prepare-nodes とオブジェクトの送信が失敗する | 置かれた認証局で、箱の中だけの置き場（`/var/lib/kaidoku/kube`）に admin の証明書と kubeconfig を作る（PR #335） |
| #327 | バックエンドのイメージに git がなく、ソースの取得で失敗する | backend の段に git を入れる（PR #337） |
| #323 | 「-」で始まるイメージ名が docker のフラグに読まれる（起動は止めない） | 断る（PR #324） |

## この環境だけの回り道

次の4つはこの VM の網と設定の都合で、Mac では要らない見込み（Mac では未確認）。

1. **イメージ:** リポジトリの Dockerfile は apt（deb.debian.org）に届かず作れない。golang の公式イメージから Go を外した土台に、tini と mise の公式のバイナリ、網の代理の CA を入れた代わりの Dockerfile を使った（`experiments/phase1-cluster-e2e/Dockerfile`）。コンポーネントの箱に gdb がないので、スナップショットは試していない。
2. **箱からの網:** 箱から GitHub と Go のモジュールに届くよう、docker の CLI の設定（`~/.docker/config.json` の proxies）で箱に代理を渡し、箱の名前を `NO_PROXY` に入れた。kaidoku-dev の設定は変えていない。
3. **Go:** mise が Go を取りに行く dl.google.com に届かないので、`go` の toolchain（proxy.golang.org から取れる）を共有の置き場の `mise/installs/go/<版>` に手で置いた。mise はそれを入れ済みとして使った。
4. **tracefs:** この VM ではホストの `/sys/kernel/tracing` がマウントされておらず、記録の開始（eBPF）が `no tracefs` で失敗した。ホストでマウントし、動いている箱の中にも `nsenter` でマウントした。作り直したあとの箱はホストのマウントをそのまま受け取った。

## 結果

| 確かめたこと | 結果 |
| --- | --- |
| 箱 | 6つとも Up（`results/boxes.txt`）。外に出ているのはバックエンドの `127.0.0.1:8080` だけ。コンポーネントの箱は CAP_BPF、CAP_PERFMON、CAP_SYS_PTRACE と tracefs、共有の置き場は読むだけ。ビルドとバックエンドの箱は追加の権限なし。docker.sock はどの箱にもない（`results/inspect.txt`。通しのあとに同じイメージと同じ定義で `up` し直して `docker inspect` で取った） |
| mTLS | 起動の直後の `GetStatus` で4つのコンポーネントが返った（`results/status.json`）。各コンポーネントの状態は箱のエージェントからしか取れないのでつながったと見ているが、どの箱へつないだかは results/ に記録なし |
| ソースの取得 | バックエンドの箱で kubernetes と etcd を git で取得（kubernetes は全部のブランチとタグで約 1.9GB、2〜3分） |
| ビルド | ビルドの箱で4つとも成功（`mise exec go@<版> -- make WHAT=... DBG=1` など） |
| 起動 | 4つとも running。etcd と kube-apiserver は箱の名前でつながった |
| Node | kaidoku-node-0 が Ready（`results/cluster.txt`）。Lease の renewTime は results/ に1回分だけ。10秒ごとに進むのは見たが、続けて取った値は results/ に記録なし |
| 送信 | replicas 3 の Deployment で、Pod 3つが kaidoku-node-0 に割り当てられ Pending（想定どおり） |
| トレース | 送信で記録が始まり、4つの箱をまたいで 209 ステップ（kube-controller-manager 83、etcd 70、kube-apiserver 32、kube-scheduler 24、`results/trace-steps.txt`）。関係しない処理が混ざっていないかは確かめていない |
| down | 箱、共有の置き場（kaidoku-shared）、ネットワーク（kaidoku-kaidoku）が消え、Mac の側の置き場（`<state>/kubernetes`）は残った（`results/after-down.txt`。`results/inspect.txt` を取ったあとの down で取った） |
| 作り直し | `up` で箱が作り直せた（`results/up-recreate.txt`、箱を作るところまで）。そのあとの `StartCluster` で4つとも running、Node は Ready になり、前の Deployment は残っていなかったのを見たが、`GetStatus` と Node の状態、かかった時間は results/ に記録なし |

時間の目安（4 CPU、見ただけで results/ に記録なし）: 最初の起動はソースの取得とビルドで約10分。作り直し（取得とビルドをやり直す）は約6分。Go のビルドのキャッシュは箱の中にあり、作り直しで消える。

## 気づいたこと

- 記録を始められないと、オブジェクトの送信もできない。tracefs がない間、`SubmitObject` は `start recording: ... no tracefs` で失敗し、Deployment は送られなかった（#301 で、送信のときに記録が途中でなければ自動で始めるようにしたため）。追跡が動かないときに送信まで止めるかは、別の Issue にした（#350）。
- コンポーネントの箱の作業用のディレクトリ（`/var/lib/kaidoku`）は volume ではなく、コンテナの書き込みの層にある。箱を作り直すと etcd のデータと証明書が消える。今回の受入条件（削除して作り直す）には合うが、0014 の「etcd のデータもそのまま使える」という利点はこの配置では成り立たない。
- Mac から `kubectl` で見るには、kube-apiserver が外に出ていないので、箱のネットワークに入る必要がある。Mac の手順では、admin の kubeconfig を箱から写し、kubectl のイメージを同じネットワークで動かす形にした（未確認）。

## 選んだ案と理由

比べる案はない。フェーズ1の箱の構成（0006、0013、0014、0015）のままで進める。#98 の受入条件の結果は、定義によって次のとおり。

- 要件（`docs/requirements.md` の「コンポーネントごとのコンテナが自動で作られ、ツールの導入とソースコードの取得が済んだうえでクラスタが起動する」）の定義では、**満たすかは未確認**。リポジトリの Dockerfile と、mise による Go の導入が、この VM では通っていない。
- 「この環境だけの回り道」の手作業（代わりの Dockerfile、箱への代理、Go の手置き、tracefs のマウント）を許す定義では、4つの不具合を直したうえで**満たす**。箱の構成、箱をまたぐビルドと起動、Node の模擬、down と箱の作り直しは、この定義で通った。作り直したあとのクラスタの起動は見ただけで results/ に記録がないので、Mac の手順で記録を取る。Mac（OrbStack、arm64）での確認は [experiments/mac-up](../../experiments/mac-up/) の手順で行う。
