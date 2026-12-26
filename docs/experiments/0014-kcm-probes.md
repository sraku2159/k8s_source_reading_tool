# 0014 kube-controller-manager の組み込みの観測箇所を実機のビルドで確かめる

- 関係する Issue: #112（#89、0002）
- 状態: Linux の VM で試した（2026-12-13）。kube-controller-manager の組み込みの観測箇所 18 か所はすべて置け、どの観測でも取り出した値は空でなかった。定義を直す Issue は立てない
- 試した環境: クラウドの作業環境の Linux の VM（Firecracker、カーネル 6.18.44、x86_64、4 CPU）。Kubernetes v1.36.0（コミット `ecf6decece6a6de25a57aad9ba90b6ce580f6f78`）の kube-controller-manager を Go 1.26.2 の `-N -l` で、etcd v3.6.8 と kube-apiserver は 0013 と同じビルド。記録はこのツールの eBPF の Tracer（`internal/adapter/tracer/ebpf`）と組み込みの観測箇所（`probecatalog/builtin`）。手順とデータは [experiments/kcm-probes](../../experiments/kcm-probes/)。

#89 では、組み込みの観測箇所の行と式を、ソースに対して静的に確かめた（`sourcecheck`）だけだった。#112 は、それが実機のビルドに置けて、式が値を読めるかを確かめる。

#112 を立てたときは本物の Delve で確かめる予定だったが、追跡の主は eBPF になった（判断の記録 0007）。そこで eBPF の Tracer で確かめる。etcd、kube-apiserver、kube-scheduler の観測箇所は 0013 の記録で確かめ済み（どれも置けて、取り出した値が空のイベントはない）なので、ここでは残りの kube-controller-manager を確かめる。

## 比べる基準

- 組み込みの定義（関数の入口の5か所と行の13か所、0002 の案C）を、そのまま `SetProbes` で置けるか。
- 置いた観測箇所ごとに、取り出した値（`Extracted`）が空でないか。
- 値が正しいかを、値を取り出した式とは別の観測と突き合わせる（README の「結論と根拠の決まり」）。
  - Deployment の名前が、送った要求の名前と一致するか。
  - ReplicaSet の所有者（`kcm-replicaset-created` の `ownerUID`）が、作った Deployment の uid（`kcm-deployment-add-event` の `uid`）のどれかか。
  - Pod の所有者（`kcm-replicaset-pod-add-event` の `ownerUID`）が、作った ReplicaSet の uid（`kcm-replicaset-created` の `uid`）のどれかか。
  - Pod を作る呼び出し（`kcm-create-pods`）の数が、作った Deployment の数 × replicas（3）か。
- 解析が壊れたものを見分けること（記録を壊すと、上の数が減ること）。

## やったこと

- etcd、kube-apiserver、kube-controller-manager（どれも `-N -l`）と Node の模擬（selfsim）を起動し、kube-controller-manager に組み込みの観測箇所をすべて eBPF の uprobe で置いた。
- 90 秒のうち 75 秒、Deployment（replicas 3、`pause:3.10`）を作り、2 秒後に replicas を 1 に変え、2 秒後に2つ前の Deployment を消す、を繰り返した。
- 記録を [analyze.py](../../experiments/kcm-probes/analyze.py) で照らし、[mutate.sh](../../experiments/kcm-probes/mutate.sh) で記録を壊して照らし直した。

送った要求（`results/run1/sent.txt`）は、作成 19、変更 19、削除 17 で、すべて成功した。

## 結果

置けた観測箇所は 18 か所すべて（`results/run1/placed.txt`、置けなかったものはない）。記録の件数（`results/run1/summary.json`）。取りこぼしは 0。取り出した値が空のイベントは、どの観測箇所でも 0 件。

| 観測箇所 | 件数 | 取り出した値 |
| --- | --- | --- |
| kcm-workqueue-add / insert / merged / push / requeue / touch | 579 / 390 / 189 / 207 / 183 / 1 | key |
| kcm-deployment-add-event / update-event | 19 / 133 | name、namespace、resourceVersion、uid |
| kcm-deployment-sync / sync-got | 248 / 231 | key / name、namespace、resourceVersion、uid |
| kcm-deployment-rs-add-event | 19 | name、namespace、ownerUID、resourceVersion、uid |
| kcm-replicaset-created / add-event | 19 / 19 | name、namespace、ownerUID、resourceVersion、uid |
| kcm-replicaset-sync / sync-got | 141 / 119 | key / name、namespace、resourceVersion、uid |
| kcm-replicaset-pod-add-event | 114 | name、namespace、ownerUID、resourceVersion、uid |
| kcm-create-pods | 57 | generateName、namespace、ownerUID |
| kcm-consistency-wrote-at | 176 | name、namespace、ownerUID、resource、resourceVersion |

値の突き合わせ（`summary.json` の `checks`）:

- Deployment の名前: `kcm-deployment-add-event` の名前の集合（19 個）は、作成に成功した Deployment の名前の集合と一致した。
- ReplicaSet の所有者: 19 件中 19 件が、作った Deployment の uid のどれかだった。
- Pod の所有者: 114 件中 114 件が、作った ReplicaSet の uid のどれかだった。
- Pod を作る呼び出し: 57 件で、19 × 3 と一致した。

`kcm-workqueue-touch` は 1 件だけだった。Touch はキューに同じキーがあって時刻だけ変える経路で、この負荷ではほとんど通らない。値は読めている。

解析が壊れたものを見分けること: `mutate.sh` で ReplicaSet の所有者を3件、Pod の所有者を3件ほかの値に変え、Deployment の名前を1件空にすると、`replicaset_owner_is_a_deployment` が 16、`pod_owner_is_a_replicaset` が 111 に減り、`empty_or_missing_values` に 1 件が出た（`detected`）。

## 選んだ案と理由

定義は直さない。#112 の完了の条件のうち、Kubernetes v1.36.0 と etcd v3.6.8 の `-N -l` のビルドに組み込みの定義をそのまま置き、各位置で取り出した値が空でないことは、0013（etcd、kube-apiserver、kube-scheduler）とこの記録（kube-controller-manager）で確かめた。

確かめていないこと:

- 本物の Delve で置くこと。追跡の主が eBPF になったので確かめない。
- v1.37.0 と etcd v3.7.0。手間に見合うかで決める、という #112 の条件どおり、今回はしていない。行の定義はバージョンごとに持ち、v1.37.0 の行は `sourcecheck` で静的に確かめてある。
- -trimpath ありのビルド（#112 が名指ししたのは -trimpath なしで、パスの末尾で行が決まること）。
