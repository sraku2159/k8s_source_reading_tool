# 0001 Node の模擬

- 関係する Issue: #2
- 状態: 実機で試した
- 試した環境:
  - マシン: OrbStack の Linux マシン `kaidoku-exp`（Ubuntu 26.04.1 LTS、arm64、11 CPU、メモリ 15GiB）。Mac は 12 コア、24GB。
  - Kubernetes: v1.36.0（コミット `ecf6decece6a6de25a57aad9ba90b6ce580f6f78`）。`.go-version` の Go 1.26.2 を mise で入れ、`make WHAT=cmd/<名前> DBG=1` で kube-apiserver、kube-controller-manager、kube-scheduler、kubectl、kubelet をビルドした。etcd は `hack/install-etcd.sh` が入れる v3.6.8。
  - コントロールプレーンは `hack/local-up-cluster.sh -O` を `START_MODE=nokubelet,nokubeproxy`、`API_BIND_ADDR=127.0.0.1` で起動した。leader election は local-up-cluster.sh のデフォルトのとおり無効（`LEADER_ELECT=false`）。監査ログは local-up-cluster.sh のデフォルトのとおり、すべてのリクエストを Metadata の水準で記録した。
  - KWOK: v0.8.0（リリースのバイナリ `kwok-linux-arm64`。コミット `156033d7df7ea0e09cea82b715fe566ea68aeeb4`）。containerd: 2.2.2（Ubuntu のパッケージ）。CNI のプラグイン: v1.9.1（local-up-cluster.sh が入れる）。
  - 試したスクリプトと手順: [experiments/node-sim/](../../experiments/node-sim/README.md)

フェーズ1では kubelet を動かさないので、kube-scheduler が Pod を Node に割り当てる（binding の POST）ところまで追跡できるように、Node を模擬する方法を選ぶ。このドキュメントは、ソースと公式ドキュメントを読んで分かったこと、実機で試す手順、実機で試した結果をまとめたものである。

## 比べる基準

要件の「[実装の前に確かめること](../requirements.md#実装の前に確かめること)」にならい、次の3つで比べる。

- 要件を満たすか。「[データの追跡とソースコードリーディングの受入条件](../requirements.md#データの追跡とソースコードリーディングの受入条件)」の、replicas: 3 の Deployment を送信する行を基準にする。具体的には次の3点を見る。
  - kube-scheduler が binding を3回 POST するところまで進む。
  - Node が Ready のまま保たれ、node lifecycle controller が付ける taint で新しい Pod の割り当てが止まることも、Pod が退去させられることも起きない。
  - 送信したデータのトレースが、受入条件に並ぶステップだけで binding の POST まで続く。模擬の処理が混ざる場合は、どの書き込みが混ざるかを把握できる。
- 計測した値。Node の準備にかかる時間、メモリ、トレースへの影響（模擬の処理が出す API リクエストの数と種類）。
- 実装と保守の手間。導入するもの、書くコードや設定の量、参照先を v1.37.0 に変えたときの追従の手間。

## Kubernetes v1.36.0 のソースで確かめたこと

3つの案に共通する前提として、Node が kube-scheduler の候補になる条件と、node lifecycle controller が Node と Pod に行うことを整理する。

### kube-scheduler が Node を候補にする条件

kube-scheduler は Node の informer で Node をキャッシュに入れ、キャッシュにある Node を候補にする（[eventhandlers.go の Node の informer への登録](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/eventhandlers.go?plain=1#L509)、[addNodeToCache](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/eventhandlers.go?plain=1#L53)）。Node が追加されると、割り当てを待っている Pod をキューに戻す（[同じ関数の中の MoveAllToActiveOrBackoffQueue](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/eventhandlers.go?plain=1#L65)）。

kube-scheduler は Node の Ready の condition を直接は見ない（`pkg/scheduler` の中に `NodeReady` を参照するコードはない）。Ready かどうかは、node lifecycle controller が condition から付ける taint を通して効く。Pod の割り当てに関係する Node の側の条件は次のとおりである。

| 条件 | 判断する場所 | 模擬で満たすこと |
| --- | --- | --- |
| effect が NoSchedule か NoExecute の taint のうち、Pod が許容しないものがない | [TaintToleration の Filter](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/framework/plugins/tainttoleration/taint_toleration.go?plain=1#L119)、[対象にする effect](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/framework/plugins/helper/taint.go?plain=1#L26) | `node.kubernetes.io/not-ready:NoSchedule` と `node.kubernetes.io/unreachable:NoSchedule` が付かない状態を保つ |
| `spec.unschedulable` が false | [NodeUnschedulable の Filter](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/framework/plugins/nodeunschedulable/node_unschedulable.go?plain=1#L145) | デフォルトの false のままにする |
| `status.allocatable.pods` が、Node に載っている Pod の数 + 1 以上 | [NodeResourcesFit の fitsRequest](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/framework/plugins/noderesources/fit.go?plain=1#L681) | `allocatable.pods` を設定する。空のときは上限が0になり「Too many pods」で外れる |
| Pod の requests が allocatable の空きに収まる | [同じ関数](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/framework/plugins/noderesources/fit.go?plain=1#L678) | requests が空の Pod では cpu と memory の判断は通る。requests のあるテンプレートも送れるように、cpu と memory も設定しておく |

候補が決まると、DefaultBinder が binding を POST する（[default_binder.go](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/framework/plugins/defaultbinder/default_binder.go?plain=1#L70)）。受入条件の最後のステップはこの POST である。

### Node を作った直後に付く taint

kube-apiserver の admission plugin の TaintNodesByCondition は、Node の作成時に必ず `node.kubernetes.io/not-ready:NoSchedule` を付ける（[admission.go の Admit](https://github.com/kubernetes/kubernetes/blob/v1.36.0/plugin/pkg/admission/nodetaint/admission.go?plain=1#L79)、[付ける taint](https://github.com/kubernetes/kubernetes/blob/v1.36.0/plugin/pkg/admission/nodetaint/admission.go?plain=1#L86)、[作成だけを扱う](https://github.com/kubernetes/kubernetes/blob/v1.36.0/plugin/pkg/admission/nodetaint/admission.go?plain=1#L44)）。この plugin はデフォルトで有効である（[plugins.go のデフォルトで有効な plugin の一覧](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/kubeapiserver/options/plugins.go?plain=1#L184)）。

この taint は node lifecycle controller が外す。Node の追加と更新のイベントで Node をキューに入れ（[イベントの登録](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/nodelifecycle/node_lifecycle_controller.go?plain=1#L405)）、`doNoScheduleTaintingPass` で condition から求めた NoSchedule の taint と今の taint を比べて、足りないものを足し、余分なものを外す（[doNoScheduleTaintingPass](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/nodelifecycle/node_lifecycle_controller.go?plain=1#L523)、[condition と taint の対応](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/nodelifecycle/node_lifecycle_controller.go?plain=1#L87)）。Ready が True なら not-ready の taint を外し、False なら `not-ready:NoSchedule` を、Unknown なら `unreachable:NoSchedule` を付ける。

つまり、Node の模擬は kube-controller-manager の node lifecycle controller が動いていることを前提にする。この controller を止めると not-ready の taint が残り、Pod の割り当ても止まる。

Node の作成時には `status` も受け付ける（[strategy.go](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/registry/core/node/strategy.go?plain=1#L95)）。そのため、Ready の condition と allocatable を持った Node を1回の POST で作れる。

### node lifecycle controller が Node を NotReady にする条件と時間

node lifecycle controller は `--node-monitor-period`（デフォルト5秒、[cloud-provider の defaults.go](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/cloud-provider/config/v1alpha1/defaults.go?plain=1#L60)、[実行の間隔](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/nodelifecycle/node_lifecycle_controller.go?plain=1#L494)）ごとに `monitorNodeHealth` を実行し、各 Node の最後の生存確認の時刻を調べる（[tryUpdateNodeHealth](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/nodelifecycle/node_lifecycle_controller.go?plain=1#L813)）。

- 生存確認の時刻は、Ready の condition の `lastHeartbeatTime` が変わったときと、`kube-node-lease` 名前空間にある Node と同じ名前の Lease の `renewTime` が進んだときに更新する（[Lease を見る箇所](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/nodelifecycle/node_lifecycle_controller.go?plain=1#L915)）。ソースのコメントにあるとおり、Node の status を一度も送らなくても、Lease を更新し続ければ Node は正常と見なされる（[コメント](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/nodelifecycle/node_lifecycle_controller.go?plain=1#L912)）。
- Ready の condition がある Node は `--node-monitor-grace-period`（デフォルト50秒）、Ready の condition がない Node は `--node-startup-grace-period`（デフォルト60秒）を猶予にする（[50秒の側の分岐](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/nodelifecycle/node_lifecycle_controller.go?plain=1#L845)、[60秒の側の分岐](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/nodelifecycle/node_lifecycle_controller.go?plain=1#L832)、[デフォルト値](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/nodelifecycle/config/v1alpha1/defaults.go?plain=1#L46)）。
- 猶予を過ぎると Ready、MemoryPressure、DiskPressure、PIDPressure の condition を Unknown にして status を更新する（[猶予の判定](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/nodelifecycle/node_lifecycle_controller.go?plain=1#L921)）。この更新で `unreachable:NoSchedule` が付き、新しい Pod は割り当てられなくなる。

退去については次のように動く。

- Ready が True でない Node は、NoExecute の taint（`not-ready` か `unreachable`）を付けるキューに入る（[processTaintBaseEviction](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/nodelifecycle/node_lifecycle_controller.go?plain=1#L764)）。taint-eviction-controller が、その taint を許容しない Pod を、許容する秒数が過ぎたら削除する（[processPodOnNode](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/tainteviction/taint_eviction.go?plain=1#L480)）。
- Pod には admission plugin の DefaultTolerationSeconds が `not-ready:NoExecute` と `unreachable:NoExecute` を300秒許容する toleration を付ける（[デフォルトの秒数](https://github.com/kubernetes/kubernetes/blob/v1.36.0/plugin/pkg/admission/defaulttolerationseconds/admission.go?plain=1#L44)、[付ける toleration](https://github.com/kubernetes/kubernetes/blob/v1.36.0/plugin/pkg/admission/defaulttolerationseconds/admission.go?plain=1#L102)、[デフォルトで有効](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/kubeapiserver/options/plugins.go?plain=1#L177)）。そのため、Node が Unknown になってから Pod が削除されるまでは、およそ50秒 + 300秒かかる。
- ただし、Node が1台だけでその Node が Ready でないときは、ゾーン全体が「full disruption」と判定され（[ComputeZoneState](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/nodelifecycle/node_lifecycle_controller.go?plain=1#L1275)）、すべての Node から NoExecute の taint を外して退去を止める（[handleDisruption](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/nodelifecycle/node_lifecycle_controller.go?plain=1#L1021)、[退去の速度を0にする](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/nodelifecycle/node_lifecycle_controller.go?plain=1#L1030)）。Node が1台の構成では、生存確認が止まっても Pod の削除は起きにくい。それでも `unreachable:NoSchedule` は付くので、新しい Pod の割り当ては止まる。フェーズ1の要件にとって問題になるのは、退去よりもこちらである。

Pod の status への書き込みについては次のとおりである。

- node lifecycle controller は、Pod に `spec.nodeName` が入ると、その Pod をキューに入れる（[podUpdated](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/nodelifecycle/node_lifecycle_controller.go?plain=1#L1074)）。Node の Ready が True でなければ、Pod の Ready の condition を False に書き換える（[processPod](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/nodelifecycle/node_lifecycle_controller.go?plain=1#L1137)）。書き換えるのは、Pod がすでに Ready の condition を持つときだけである（[MarkPodsNotReady](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/util/node/controller_utils.go?plain=1#L134)）。
- この Pod のキューへの出し入れは、どの案でも binding のあとに kube-controller-manager で起きる。送信したデータの Pod に関係する処理なので、トレースの関連付けの対象になりうる。

### どの案でも起きる Node まわりの処理

- kube-controller-manager の ttl-controller は、Node に `node.alpha.kubernetes.io/ttl` の annotation を付ける（[patchNodeWithAnnotation](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/ttl/ttl_controller.go?plain=1#L271)）。Node の作成ごとに1回の PATCH が起きる。
- `kube-node-lease` 名前空間は kube-apiserver が起動時に作る（[システムの名前空間の一覧](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-apiserver/app/options/options.go?plain=1#L94)）。模擬の側では Lease だけを作ればよい。
- 実際の kubelet は Lease の期間を40秒にし（[kubelet の defaults.go](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/kubelet/apis/config/v1beta1/defaults.go?plain=1#L152)）、その4分の1の10秒ごとに更新する（[更新の間隔の割合](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/kubelet/kubelet.go?plain=1#L239)）。模擬でもこの値に合わせる。
- Lease の更新は Node の模擬に限らず、kube-controller-manager と kube-scheduler の leader election でも起きる。受入条件の「送信中に起きるリースの更新などの処理を確認する」の行が求めるとおり、トレースからはどの案でも Lease の更新を除く必要がある。

### 準備の順序

Deployment を送る前に Node を割り当て可能な状態にしておく。Node より先に Pod ができると、Pod は一度割り当てに失敗してキューで待ち、Node の追加や taint の削除のイベントで戻される（[TaintToleration の isSchedulableAfterNodeChange](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/framework/plugins/tainttoleration/taint_toleration.go?plain=1#L96)）。この場合、トレースに割り当ての失敗と再試行が混ざる。Node の準備はクラスタの起動の一部として行い、etcd のデータを初期化して起動し直したときも作り直す。

## KWOK を使う案

### KWOK の仕組み

KWOK の `kwok` コマンドは、kubeconfig で既存の kube-apiserver につなぎ、選んだ Node と、その Node に割り当てられた Pod の status を Stage の定義に従って書き換える（[`kwok` out of Cluster](https://kwok.sigs.k8s.io/docs/user/kwok-out-cluster/)、[Manage Nodes and Pods](https://kwok.sigs.k8s.io/docs/user/kwok-manage-nodes-and-pods/)）。Node は KWOK が作るのではなく、利用者が Node オブジェクトを作り、KWOK がそれを管理する。

- 管理する Node は `--manage-single-node`、`--manage-nodes-with-label-selector`、`--manage-nodes-with-annotation-selector`、`--manage-all-nodes` のどれかで選ぶ（[root.go のフラグ](https://github.com/kubernetes-sigs/kwok/blob/v0.8.0/pkg/kwok/cmd/root.go?plain=1#L88)）。
- Stage は、条件（`selector`）、待ち時間（`delay`）、書き換える内容（`next.statusTemplate`）の組である（[Stages Configuration](https://kwok.sigs.k8s.io/docs/user/stages-configuration/)）。
  - `node-initialize` は Ready が True でない Node に、Ready を True にした condition と allocatable（未設定なら cpu 1k、memory 1Ti、pods 1M）を書き込む（[node-initialize.yaml の selector](https://github.com/kubernetes-sigs/kwok/blob/v0.8.0/kustomize/stage/node/fast/node-initialize.yaml?plain=1#L9)、[allocatable](https://github.com/kubernetes-sigs/kwok/blob/v0.8.0/kustomize/stage/node/fast/node-initialize.yaml?plain=1#L61)、[Ready の condition の中身](https://github.com/kubernetes-sigs/kwok/blob/v0.8.0/pkg/utils/gotpl/funcs.go?plain=1#L87)）。
  - `node-heartbeat-with-lease` は Ready の Node の condition を、600秒に最大610秒の揺らぎを足した間隔で書き直す（[delay](https://github.com/kubernetes-sigs/kwok/blob/v0.8.0/kustomize/stage/node/heartbeat-with-lease/node-heartbeat-with-lease.yaml?plain=1#L20)）。
  - `pod-ready` は割り当てられた Pending の Pod を Running にし、Ready などの condition と podIP を書き込む（[pod-ready.yaml](https://github.com/kubernetes-sigs/kwok/blob/v0.8.0/kustomize/stage/pod/fast/pod-ready.yaml?plain=1#L88)）。
- Lease の更新は Stage ではなく KWOK に組み込まれた処理で、`--node-lease-duration-seconds`（設定ファイルのデフォルトは40秒、[defaults](https://github.com/kubernetes-sigs/kwok/blob/v0.8.0/pkg/apis/config/v1alpha1/zz_generated.defaults.go?plain=1#L109)）の4分の1の間隔で更新する（[initNodeLeaseController](https://github.com/kubernetes-sigs/kwok/blob/v0.8.0/pkg/kwok/controllers/controller.go?plain=1#L250)）。
- Stage は `--config` で渡す設定ファイル（KwokConfiguration と Stage を `---` で区切って並べた YAML）か、`--enable-crds=Stage` を付けたときの CRD から読む。設定ファイルにも CRD にも Stage がないと起動に失敗し、Pod の Stage だけがないときは警告を出して起動する（[root.go](https://github.com/kubernetes-sigs/kwok/blob/v0.8.0/pkg/kwok/cmd/root.go?plain=1#L176)、[起動の失敗](https://github.com/kubernetes-sigs/kwok/blob/v0.8.0/pkg/kwok/cmd/root.go?plain=1#L180)）。公式ドキュメントの out of Cluster のページは「デフォルトの動きは fast の Stage で決まる」と書いているが、v0.8.0 の `kwok` コマンドのソースでは、デフォルトの Stage を組み込んでいるのは `kwokctl` だけである（[kwokctl の getDefaultNodeStages](https://github.com/kubernetes-sigs/kwok/blob/v0.8.0/pkg/kwokctl/runtime/cluster.go?plain=1#L297)）。このため、Stage は設定ファイルで明示的に渡す。この食い違いは実機で確かめる。
- 公式ドキュメントの「in Cluster」の手順は KWOK を Pod としてクラスタの中で動かすもので、Pod を起動できる kubelet を前提にしている。フェーズ1では out of Cluster の手順で、OrbStack の Linux マシンの上でコントロールプレーンと並べてプロセスとして動かす。
- バイナリはリリースの `kwok-linux-amd64` か `kwok-linux-arm64` を使う（[Installation](https://kwok.sigs.k8s.io/docs/user/installation/)）。下調べの時点の最新のリリースは v0.8.0 で、`supported_releases.txt` には Kubernetes 1.36 が含まれている。

### KWOK で要件を満たす見込み

- binding の POST まで進む見込みは高い。Node を作ると TaintNodesByCondition が not-ready の taint を付け、KWOK の `node-initialize` が Ready を True にし、node lifecycle controller が taint を外す。そのあと kube-scheduler は Node を候補にする。公式ドキュメントの例は Node に `kwok.x-k8s.io/node=fake:NoSchedule` の taint を付けて Deployment に toleration を足しているが、これは本物の Node と同居させるためのものである。フェーズ1のクラスタの Node は模擬の Node だけなので、この taint は省く。付けると、送信する Deployment のテンプレートに toleration を足す必要が出る。
- Node が Ready のまま保たれる見込みは高い。KWOK が10秒ごとに Lease を更新し、ソースのとおりなら生存確認の間隔は猶予の50秒に収まる。
- トレースへの混ざり方は、渡す Stage で変わる。
  - fast の Stage（`stage-fast.yaml`）をそのまま渡すと、binding のあとに KWOK が `pod-ready` で各 Pod の status を書き換える。この書き込みは送信したデータの Pod への書き込みなので、トレースに関連付けられる。続いて ReplicaSet と Deployment の status の更新も起きる。受入条件が並べるステップは binding までなので、これは余分なステップになる。
  - Node の Stage（`node-initialize` と `node-heartbeat-with-lease`）だけを渡せば、Pod は Pending のまま残り、KWOK の書き込み先は Node と Lease だけになる（ソースからの推測。実機で確かめる）。KWOK が出す書き込みは、Node の status の初期化（1回）、Lease の更新（10秒ごと）、Node の status の書き直し（10〜20分ごと）になる。
- 実装と保守の手間: 実行環境の定義に KWOK のバイナリの取得（バージョンの固定を含む）と設定ファイルを足す。書くのは設定ファイルだけで、コードはほぼ要らない。参照先を v1.37.0 に変えたときは、Node と Lease は安定版の API なので、同じ KWOK で動く見込みが高い（推測）。KWOK のリリースと Kubernetes のバージョンの対応は、参照先を変えるたびに確かめる。

### KWOK で試す手順

OrbStack の Linux マシンで、コントロールプレーンを起動し、管理者用の kubeconfig を `KUBECONFIG` に設定した状態から始める。

1. KWOK のバイナリと Stage の定義を取得する。

   ```bash
   KWOK_VERSION=v0.8.0
   ARCH=$(uname -m | sed -e s/x86_64/amd64/ -e s/aarch64/arm64/)
   mkdir -p ~/kwok && cd ~/kwok
   curl -fL -o kwok "https://github.com/kubernetes-sigs/kwok/releases/download/${KWOK_VERSION}/kwok-linux-${ARCH}"
   chmod +x kwok
   ./kwok --version
   curl -fL -o stage-fast.yaml "https://github.com/kubernetes-sigs/kwok/releases/download/${KWOK_VERSION}/stage-fast.yaml"
   curl -fL -o node-initialize.yaml "https://raw.githubusercontent.com/kubernetes-sigs/kwok/${KWOK_VERSION}/kustomize/stage/node/fast/node-initialize.yaml"
   curl -fL -o node-heartbeat-with-lease.yaml "https://raw.githubusercontent.com/kubernetes-sigs/kwok/${KWOK_VERSION}/kustomize/stage/node/heartbeat-with-lease/node-heartbeat-with-lease.yaml"
   ```

2. 設定ファイルを2種類作る。Node の Stage だけのものと、fast の Stage をすべて含むものである。設定ファイルには Stage だけを並べる（先頭に KwokConfiguration を置いたときに起動に失敗したことは、[KWOK を試した結果](#kwok-を試した結果)に書く）。

   ```bash
   { cat node-initialize.yaml; echo '---'; cat node-heartbeat-with-lease.yaml; } > kwok-node-only.yaml
   cp stage-fast.yaml kwok-fast.yaml
   ```

3. 先に Node の模擬の効き目を見る Pod を作っておく（[共通の計測](#共通の計測)の Node の準備にかかる時間を参照）。

4. KWOK を起動する。まず Node の Stage だけで試す。

   ```bash
   ./kwok --kubeconfig="$KUBECONFIG" --config=kwok-node-only.yaml \
     --manage-single-node=sim-node-0 \
     --node-lease-duration-seconds=40 \
     --node-ip=10.0.0.1 --cidr=10.0.0.0/24 \
     > kwok.log 2>&1 &
   echo $! > kwok.pid
   ```

   起動のログに「No pod stages found」の警告が出て、起動が続くことを確かめる。

5. Node を作る。status は KWOK の `node-initialize` に書かせるので、metadata だけを渡す。

   ```bash
   kubectl create -f - <<EOF
   apiVersion: v1
   kind: Node
   metadata:
     name: sim-node-0
     labels:
       kubernetes.io/hostname: sim-node-0
       kubernetes.io/os: linux
       kubernetes.io/arch: ${ARCH}
   EOF
   kubectl get node sim-node-0 -o jsonpath='{.spec.taints}{"\n"}{.status.conditions[?(@.type=="Ready")].status}{"\n"}{.status.allocatable}{"\n"}'
   kubectl -n kube-node-lease get lease sim-node-0 -o jsonpath='{.spec.renewTime}{"\n"}'
   ```

6. [共通の計測](#共通の計測)の手順で、Deployment の送信、10分間の放置、API リクエストの集計を行う。
7. クラスタを停止して etcd のデータを初期化し、手順4の設定ファイルを `kwok-fast.yaml` に替えて同じことを行う。Pod の status への書き込みがどれだけ増えるかを比べる。

### KWOK で計測する値

- Node の準備にかかる時間: `kubectl create` で Node を作ってから、先に作った Pod に `spec.nodeName` が入るまでの時間（[共通の計測](#共通の計測)）。内訳として、KWOK の status の書き込みと node lifecycle controller の taint の削除の時刻を、監査ログの `requestReceivedTimestamp` から読む。
- メモリ: KWOK のプロセスの RSS。Deployment の送信の前と、10分間の放置のあとに `ps -o rss= -p "$(cat kwok.pid)"` で読む。
- トレースへの影響: 監査ログを userAgent が `kwok/` で始まるもので絞り、リソースと動詞ごとの件数を数える。Node の Stage だけのときと fast の Stage のときで比べる。KWOK の userAgent は client-go のデフォルトで、実行ファイルの名前から作られる（[DefaultKubernetesUserAgent](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/rest/config.go?plain=1#L530)）。実際の値は監査ログで確かめる。
- 実装と保守の手間: 実行環境の定義に足す行数と、設定ファイルの行数。

### KWOK を試した結果

Node の Stage だけを渡す形（以下 node-only）で5回、fast の Stage をすべて渡す形（以下 fast）で1回試した。どちらもコントロールプレーンを新しい etcd のデータで起動し直してから行い、node-only の5回目と fast の1回は Deployment の送信と10分間の放置まで行った。

- 下調べの手順どおりに設定ファイルの先頭に `kind: KwokConfiguration` と `options: {}` を置くと、KWOK は「No pod stages found」の警告のあと、「failed to init node lease controller: failed to create node leases controller: node leases parallelism must be greater than 0」で終了した。Node は作られたが誰も status を書かないので、作成の 61.2 秒後に kube-controller-manager が Ready を Unknown（「Kubelet never posted node status.」）にし、`unreachable:NoSchedule` が付いて probe の Pod は割り当てられなかった（[node-writes.tsv](../../experiments/node-sim/results/kwok-node-header-fail/node-writes.tsv)、[kcm-node-health.log](../../experiments/node-sim/results/kwok-node-header-fail/kcm-node-health.log)、[kwok.log](../../experiments/node-sim/results/kwok-node-header-fail/kwok.log)）。KwokConfiguration を省いて Stage だけを並べると起動した。KWOK は設定ファイルに KwokConfiguration がないときだけデフォルト値（Lease を更新する並列数の4など）を入れる（[vars.go の GetKwokConfiguration](https://github.com/kubernetes-sigs/kwok/blob/v0.8.0/pkg/config/vars.go?plain=1#L111)、[デフォルト値](https://github.com/kubernetes-sigs/kwok/blob/v0.8.0/pkg/apis/config/v1alpha1/zz_generated.defaults.go?plain=1#L63)）。設定ファイルの KwokConfiguration にデフォルト値を入れる処理は読んだ範囲では見つからなかった（推測）。
- Stage を設定ファイルで渡すと、node-only では「No pod stages found」の警告を出して起動を続けた。下調べで確かめるとしていた、`kwok` コマンドが Stage を組み込んでいないことは、この警告と、渡さなかった Pod の Stage が動かないことで確かめられた。
- binding の POST まで進んだ。node-only でも fast でも、probe の Pod、Deployment の3つの Pod、10分後に足した4つ目の Pod が `sim-node-0` に割り当てられた。
- Node の作成のあと、KWOK が Node の status を1〜3回 PATCH し（`node-initialize`）、kube-controller-manager が not-ready の taint を外した。node-only の5回と fast の1回で、作成から kube-controller-manager の最後の PATCH までは 0.14〜0.94 秒だった。0.94 秒かかった回では、kube-scheduler が taint の外れる前の Node で probe の Pod をもう一度試して失敗し、binding がそのぶん遅れた。
- 10分間の放置のあとも、taint は空、Ready は True、Pod は3つのまま残り、NodeNotReady のイベントと kube-controller-manager の「Node is unresponsive」などのログは0件だった。
- 送信から4つ目の Pod の割り当てまで（約10分20秒）に KWOK が出した書き込みは、次のとおりだった。
  - node-only: Lease の Update 61件と、Node の status の PATCH 1件（`node-heartbeat-with-lease`）。送信したデータの Pod への書き込みは0件で、Pod は binding のあと Pending のまま残った。下調べでの推測のとおりだった。
  - fast: node-only の分に加えて、送信したデータの Pod の status の PATCH が4件（`pod-ready`。各 Pod の binding の 0.004〜0.007 秒後。[simulator-pod-writes.tsv](../../experiments/node-sim/results/kwok-fast-full/simulator-pod-writes.tsv)、[send-and-bindings.tsv](../../experiments/node-sim/results/kwok-fast-full/send-and-bindings.tsv)）。Pod は Running になり、podIP が入った。これを受けて kube-controller-manager の ReplicaSet の status の更新が4件から6件に、Deployment の status の更新が9件から10件に増えた。受入条件が並べるステップは binding までなので、これらは余分なステップになる。
- fast では、送信の前に kubectl で probe の Pod を削除すると、KWOK が `pod-delete` の Stage で Pod を消した（DELETE 2件。送信の前なので、上の件数には含めない）。node-only と自前で更新する案では、Node に割り当てられた Pod を削除すると、kubelet がいないので `deletionTimestamp` が付いたまま残る。送信したデータを消す操作は受入条件にないが、作り直すときは強制削除（`--grace-period=0 --force`）が要る。

### KWOK で計測した値

| 値 | node-only | fast | 測り方 |
| --- | --- | --- | --- |
| Node の準備にかかる時間 | 中央値 1.28 秒（0.96〜1.68 秒、5回）。kubectl wait で測ると中央値 1.41 秒 | 1.83 秒（1回）。kubectl wait で測ると 1.94 秒 | 監査ログの Node の POST から probe の binding の POST まで（[readiness.tsv](../../experiments/node-sim/results/readiness.tsv)）。KWOK は先に起動しておいた。多くは kube-scheduler の待ち（[Node の準備にかかる時間の内訳](#node-の準備にかかる時間の内訳)） |
| メモリ（RSS） | 送信の前 49.7 MiB、10分後 27.0 MiB | 送信の前 51.6 MiB、10分後 28.8 MiB | `ps -o rss=` |
| 模擬の処理の書き込み | Lease の Update 61件、Node の status の PATCH 1件 | node-only の分と、Pod の status の PATCH 4件 | 送信から4つ目の Pod の割り当てまでの監査ログを userAgent（`kwok/v0.8.0`）で数えた（`results/<案>-full/audit-summary.txt`） |
| 用意にかかった時間 | バイナリと Stage の定義の取得に41秒 | 同じ | `10-prepare-cases.sh` |
| 設定の量 | Stage の定義145行（取得したものをつなぐだけ） | 292行（`stage-fast.yaml` のまま） | `wc -l` |

## Node と Lease を自前で更新する案

### 自前で更新する仕組み

kaidoku-dev が、クラスタの起動の最後に次の2つを行う。

- Ready の condition を True にし、allocatable と capacity を設定した Node を1回の POST で作る。Node の作成では status も受け付ける（[strategy.go](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/registry/core/node/strategy.go?plain=1#L95)）。
- `kube-node-lease` 名前空間に Node と同じ名前の Lease を作り、10秒ごとに `spec.renewTime` を進める。node lifecycle controller は Lease の `renewTime` が進めば生存確認の時刻を更新する（[Lease を見る箇所](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/nodelifecycle/node_lifecycle_controller.go?plain=1#L915)）ので、生存確認は Lease の更新だけで足りる。

TaintNodesByCondition が付けた not-ready の taint は、Ready が True なので node lifecycle controller が外す。この流れは KWOK を使う案と同じで、違いは Ready を True にするのが Node の作成時か KWOK の書き込みかである。

ほかに考えられるやり方と、それぞれの問題は次のとおりである。

- Ready の condition を省く: Lease を更新していれば Unknown にはされずに済むが、Lease の更新が止まると60秒の猶予のあとに Unknown にされ、`unreachable:NoSchedule` が付く。また、`kubectl get node` の表示が NotReady になり、読み手が誤解しやすい。
- Lease の更新を省く: 50秒後に Unknown になり、新しい Pod の割り当てが止まる。
- kube-controller-manager の `--controllers` から node-lifecycle-controller を外す: not-ready の taint を外す処理も止まるので、自分で taint を外す必要が出る。デフォルトの設定でコントロールプレーンを動かすという要件からも外れる。

### 自前で更新して要件を満たす見込み

- binding の POST まで進む見込みは高い。ソースで確かめた条件（taint、unschedulable、allocatable.pods）をすべて直接満たせる。
- Node が Ready のまま保たれる見込みは高い。Lease を10秒ごとに更新すれば、生存確認の間隔は猶予の50秒に収まる。Lease の更新が止まった場合も、Node が1台なら NoExecute の taint は外され、Pod の削除は起きにくい（[handleDisruption](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controller/nodelifecycle/node_lifecycle_controller.go?plain=1#L1021)）。ただし新しい Pod の割り当ては止まるので、更新が止まったことを検知してログに出す。
- トレースへの混ざり方は3案の中で一番少ない見込みである。模擬が出す書き込みは Node の作成（1回）、Lease の作成（1回）、Lease の更新（10秒ごと）だけで、書き込み先は Node と Lease に限られる。Pod は binding のあと Pending のまま残る。
- 実装と保守の手間: 追加のツールなしで実装できる。kaidoku-dev の中に、Node と Lease を作り、Lease を更新し続ける処理を書く。分量は client-go を使って100行前後と見込む（推測）。保守では、Node の Ready の扱いや Lease による生存確認の仕組みが Kubernetes 側で変わったときに追従する必要がある。参照先を変えたときは、[Kubernetes v1.36.0 のソースで確かめたこと](#kubernetes-v1360-のソースで確かめたこと)の各箇所を読み直して確かめる。

### 自前で更新して試す手順

OrbStack の Linux マシンで、コントロールプレーンを起動し、管理者用の kubeconfig を `KUBECONFIG` に設定した状態から始める。試行ではシェルと kubectl で模擬し、仕組みが成り立つかを確かめる。採用したら kaidoku-dev の中で同じことを client-go で実装する。

1. 先に Node の模擬の効き目を見る Pod を作っておく（[共通の計測](#共通の計測)の Node の準備にかかる時間を参照）。
2. Node と Lease を作る。

   ```bash
   ARCH=$(uname -m | sed -e s/x86_64/amd64/ -e s/aarch64/arm64/)
   NOW=$(date -u +%Y-%m-%dT%H:%M:%SZ)
   NOW_MICRO=$(date -u +%Y-%m-%dT%H:%M:%S.%6NZ)
   kubectl create -f - <<EOF
   apiVersion: v1
   kind: Node
   metadata:
     name: sim-node-0
     labels:
       kubernetes.io/hostname: sim-node-0
       kubernetes.io/os: linux
       kubernetes.io/arch: ${ARCH}
   status:
     capacity: {cpu: "4", memory: 8Gi, pods: "110"}
     allocatable: {cpu: "4", memory: 8Gi, pods: "110"}
     conditions:
     - type: Ready
       status: "True"
       reason: KubeletReady
       message: simulated by kaidoku-dev
       lastHeartbeatTime: "${NOW}"
       lastTransitionTime: "${NOW}"
   EOF
   kubectl create -f - <<EOF
   apiVersion: coordination.k8s.io/v1
   kind: Lease
   metadata:
     name: sim-node-0
     namespace: kube-node-lease
   spec:
     holderIdentity: sim-node-0
     leaseDurationSeconds: 40
     renewTime: "${NOW_MICRO}"
   EOF
   ```

3. Lease を10秒ごとに更新する。

   ```bash
   while sleep 10; do
     kubectl -n kube-node-lease patch lease sim-node-0 --type=merge \
       -p "{\"spec\":{\"renewTime\":\"$(date -u +%Y-%m-%dT%H:%M:%S.%6NZ)\"}}" >/dev/null
   done &
   echo $! > lease-loop.pid
   ```

4. Node の taint と condition を確かめる。`spec.taints` が空になり、Ready が True のままであることを見る。

   ```bash
   kubectl get node sim-node-0 -o jsonpath='{.spec.taints}{"\n"}{.status.conditions[?(@.type=="Ready")].status}{"\n"}'
   ```

5. [共通の計測](#共通の計測)の手順で、Deployment の送信、10分間の放置、API リクエストの集計を行う。
6. 追加で、Lease の更新を止めたときの動きを確かめる。`kill "$(cat lease-loop.pid)"` のあと、50秒前後で Ready が Unknown になり `unreachable:NoSchedule` が付くこと、kube-controller-manager のログに「Entering master disruption mode」が出て NoExecute の taint が外されることを確かめる。これはソースから読んだ動きを実機で確かめるための手順で、要件の判断は手順5までの結果で行う。

### 自前で更新して計測する値

- Node の準備にかかる時間: `kubectl create` で Node を作ってから、先に作った Pod に `spec.nodeName` が入るまでの時間（[共通の計測](#共通の計測)）。
- メモリ: 試行のシェルのループは kubectl を毎回起動するので、そのメモリは実装したときの値とかけ離れる。試行では計測を省き、kaidoku-dev に実装したあとで、模擬の処理を有効にしたときと無効にしたときの kaidoku-dev のプロセスの RSS の差を測る。
- トレースへの影響: 監査ログを userAgent が `kubectl/` で始まり、対象が `sim-node-0` の Node か Lease であるもので絞り、件数を数える。KWOK を使う案と同じ時間の幅で比べる。
- 実装と保守の手間: 試行のシェルの行数と、kaidoku-dev に実装したときの行数。

### 自前で更新して試した結果

試行ではシェルのループの代わりに、kaidoku-dev に組み込むときと同じ形の試作 [selfsim](../../experiments/node-sim/selfsim/main.go)（client-go、userAgent は `kaidoku-node-sim`）を書いて動かした。Ready の condition と allocatable を持った Node を1回の POST で作り、Lease を作って10秒ごとに Update で `renewTime` を進める。コントロールプレーンを新しい etcd のデータで起動し直して5回試し、5回目は Deployment の送信と10分間の放置まで行った。

- binding の POST まで進んだ。先に作った probe の Pod も、Deployment の3つの Pod も、10分後に足した4つ目の Pod も `sim-node-0` に割り当てられた。
- Node の作成から 0.2 秒以内に、kube-controller-manager が Node を3〜4回 PATCH し、not-ready の taint が外れた（PATCH には ttl-controller の annotation も含まれる。監査ログの Metadata の水準では中身を区別できない）。KWOK の場合と違い、Node の status を書き込むのは作成の1回だけである。
- 10分間の放置のあとも、taint は空、Ready は True、Pod は3つのまま残り、NodeNotReady のイベントと kube-controller-manager の「Node is unresponsive」などのログは0件だった。Lease の更新だけで、node lifecycle controller は Node を正常と見なし続けた。下調べで一番の不確かな点としていたこの前提は、実機で成り立った。
- 送信から4つ目の Pod の割り当てまで（約10分20秒）に selfsim が出したリクエストは、Lease の Update の62件だけだった。送信したデータの Pod、ReplicaSet、Deployment への書き込みは、kubectl、kube-controller-manager、kube-scheduler からのものだけで、受入条件に並ぶステップと、kube-controller-manager による Deployment と ReplicaSet の status の更新、Event の作成だった。Pod は binding のあと Pending のまま残った。
- 追加で、selfsim を止めて Lease の更新を止めた。50.5 秒後に Ready が Unknown になり、`node.kubernetes.io/unreachable:NoSchedule` が付いた。kube-controller-manager のログに「Node is unresponsive. Adding it to the Taint queue」と「Controller detected that all Nodes are not-Ready. Entering master disruption mode」が出て、NoExecute の taint は付かなかった。下調べでソースから読んだ動き（猶予の50秒、Node が1台のときの full disruption）のとおりだった。

### 自前で更新して計測した値

| 値 | 結果 | 測り方 |
| --- | --- | --- |
| Node の準備にかかる時間 | 中央値 1.65 秒（1.00〜1.84 秒、5回）。kubectl wait で測ると中央値 1.72 秒 | 監査ログの Node の POST から probe の binding の POST まで（[readiness.tsv](../../experiments/node-sim/results/readiness.tsv)）。内訳は監査ログで、Node の POST から kube-controller-manager の最後の PATCH までが 0.02〜0.19 秒、残りは kube-scheduler の待ち（[Node の準備にかかる時間の内訳](#node-の準備にかかる時間の内訳)） |
| メモリ（RSS） | 送信の前 37.4 MiB、10分後 35.4 MiB | `ps -o rss=`。selfsim は client-go を使った単独のプロセス。kaidoku-dev に組み込むと client-go は共有になるので、増える分はこれより小さい見込み（推測） |
| 模擬の処理のリクエスト | 送信から約10分20秒で Lease の Update 62件。Node への書き込みは0件 | 監査ログを userAgent で数えた（[experiments/node-sim/summarize.sh](../../experiments/node-sim/summarize.sh)） |
| Lease の更新を止めてから Ready が Unknown になるまで | 50.5 秒 | selfsim を止めてから、1秒ごとに Ready の condition を読んだ |
| 書いたコードの量 | Go で146行（コメントと空行を含む）。依存は client-go だけ | `selfsim/main.go` |

## kubelet を動かす案

### kubelet を動かす仕組み

参照先のソースから kubelet をビルドし、OrbStack の Linux マシンでコンテナランタイム（containerd）と CNI のプラグインと一緒に動かす。kubelet は自分で Node を登録し、Node の status と Lease を更新する。hack/local-up-cluster.sh の `install_cni` と `start_kubelet` が手順の参考になる（[install_cni](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/local-up-cluster.sh?plain=1#L1310)、[start_kubelet](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/local-up-cluster.sh?plain=1#L888)）。

kubelet が Ready を True にするのは、コンテナランタイムとそのネットワークの準備ができ、cpu、memory、pods の capacity がそろったときである（[ReadyCondition の判定](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/kubelet/nodestatus/setters.go?plain=1#L492)、[ランタイムのネットワークの状態](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/kubelet/kubelet.go?plain=1#L3261)）。CNI の設定が欠けると Ready が False のままになり、node lifecycle controller が `not-ready:NoSchedule` を付けるので、Pod の割り当ても止まる。

### kubelet を動かして要件を満たす見込み

- binding の POST まで進む見込みは、containerd と CNI の準備ができれば高い。OrbStack の Linux マシンで containerd と kubelet が cgroup を扱えるかは実機で確かめる（推測では systemd が動くマシンなら扱える）。
- node lifecycle controller に NotReady にされない見込みは高い。本物の kubelet が Lease を更新する。
- トレースへの混ざり方は3案の中で一番多い見込みである。binding のあと、kubelet は Pod を受け取り、イメージの取得、サンドボックスとコンテナの作成を行い、Pod の status を何度も書き換える。これはフェーズ2で追跡する対象で、フェーズ1のトレースでは binding のあとの余分なステップになる。kubelet の Node の status の更新（変化がなくても定期的に送る）と Lease の更新も加わる。
- 実装と保守の手間: 3案の中で一番大きい。kubelet のビルド、containerd と CNI のプラグインの導入、root での実行、kubelet の証明書と kubeconfig の用意が要る。一方で、参照先のソースから kubelet をビルドするので、kubelet のバージョンは常に参照先と一致する。フェーズ2で kubelet を追加するときの準備にもなる。

### kubelet を動かして試す手順

OrbStack の Linux マシンで、コントロールプレーンを起動し、管理者用の kubeconfig を `KUBECONFIG` に設定した状態から始める。Ubuntu のマシンを想定する。

1. kubelet をビルドする。

   ```bash
   cd ~/kubernetes
   make WHAT=cmd/kubelet
   ls -l _output/bin/kubelet
   ```

2. containerd と CNI のプラグインを入れ、containerd の cgroup ドライバを systemd にする。

   ```bash
   sudo apt-get update
   sudo apt-get install -y containerd containernetworking-plugins
   sudo mkdir -p /etc/containerd
   containerd config default | sudo tee /etc/containerd/config.toml >/dev/null
   sudo sed -i 's/SystemdCgroup = false/SystemdCgroup = true/' /etc/containerd/config.toml
   sudo systemctl restart containerd
   ```

   Ubuntu の containernetworking-plugins はプラグインを `/usr/lib/cni` に置くので、containerd の設定の CNI の `bin_dir` をそこに向けるか、`/opt/cni/bin` にリンクを張る。

3. CNI の設定を置く。hack/local-up-cluster.sh の `install_cni` と同じ ptp の設定（`/etc/cni/net.d/10-containerd-net.conflist`）を使う（[CNI の設定](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/local-up-cluster.sh?plain=1#L1346)）。
4. kubelet の設定ファイルを作る。

   ```bash
   cat > ~/kubelet-config.yaml <<EOF
   apiVersion: kubelet.config.k8s.io/v1beta1
   kind: KubeletConfiguration
   cgroupDriver: systemd
   failSwapOn: false
   containerRuntimeEndpoint: unix:///run/containerd/containerd.sock
   authentication:
     anonymous: {enabled: false}
     webhook: {enabled: true}
   authorization:
     mode: Webhook
   EOF
   ```

5. kubelet を起動する。試行では管理者用の kubeconfig を使い、kubelet 用の証明書の用意は採用したときに行う。

   ```bash
   sudo ~/kubernetes/_output/bin/kubelet \
     --kubeconfig="$KUBECONFIG" \
     --config="$HOME/kubelet-config.yaml" \
     --hostname-override=sim-node-0 \
     > ~/kubelet.log 2>&1 &
   ```

6. Node の Ready と taint を確かめる。Ready が False のときは、kubelet のログで「Container runtime network not ready」などの原因を確かめる。
7. [共通の計測](#共通の計測)の手順で、Deployment の送信、10分間の放置、API リクエストの集計を行う。Deployment のイメージは、実際に取得できる `registry.k8s.io/pause:3.10` を使う。

### kubelet を動かして計測する値

- Node の準備にかかる時間: kubelet の起動から、先に作った Pod に `spec.nodeName` が入るまでの時間（[共通の計測](#共通の計測)）。kubelet のビルドにかかる時間も別に記録する。
- メモリ: kubelet、containerd、containerd-shim のプロセスの RSS の合計。Deployment の送信の前と、10分間の放置のあとに読む。
- トレースへの影響: 監査ログを userAgent が `kubelet/` で始まるもので絞り、件数を数える。Pod の status への書き込みの件数を別に数える。
- 実装と保守の手間: 実行環境の定義に足す手順の数と、root での実行や証明書など、この案だけで要る準備の数。

### kubelet を動かして試した結果

手順を少し変え、kubelet の起動は `hack/local-up-cluster.sh -O` を `START_MODE=kubeletonly` で実行して行った。kubelet の証明書と kubeconfig の作成、CNI のプラグインの取得と ptp の設定、kubelet の設定ファイルの作成、kubelet のサービング証明書の CSR の承認を、このスクリプトがまとめて行う。kubelet は `sudo` で root として動く。待ち受けは local-up-cluster.sh のデフォルトのとおり `127.0.0.1` である。containerd は Ubuntu のパッケージ（2.2.2）を入れ、`containerd config default` の設定のまま使った。コントロールプレーンを起動し直して5回試し、最後の回は Deployment の送信と10分間の放置まで行った。

- OrbStack の Linux マシンで kubelet と containerd は動き、Node は Ready になった。kubelet は Node を Ready が False の状態で登録し、約1秒後に Ready を True に書き換え、kube-controller-manager が not-ready の taint を外した。
- binding の POST まで進んだ。probe の Pod、Deployment の3つの Pod、4つ目の Pod が `sim-node-0` に割り当てられた。10分間の放置のあとも taint は空、Ready は True、Pod は3つのまま残り、NodeNotReady のイベントと kube-controller-manager の「Node is unresponsive」などのログは0件だった。
- 最初の full の回では、Pod が ContainerCreating のまま止まった。CNI の ptp のプラグインが「failed to locate iptables: exec: "iptables": executable file not found in $PATH」で失敗し、サンドボックスを作れなかった。OrbStack の Ubuntu のマシンには iptables が入っていない。割り当てまでは進むが、kubelet がサンドボックスの作成を繰り返し、送信から10分間に Event の作成30件と PATCH 51件が加わった。iptables を入れて full の回をやり直すと、Pod は Running になった（以下の値はやり直した回のもの）。
- 送信から4つ目の Pod の割り当てまで（約10分20秒）に kubelet が出した書き込みは、Lease の Update 60件、Node の status の PATCH 2件、送信したデータの Pod の status の PATCH 10件、Event の作成9件（Pod ごとに3件。監査ログの Metadata の水準では理由が見えないが、イメージの取得、コンテナの作成、起動の Event と推測する）、ServiceAccount のトークンの作成3件だった。Pod の status の PATCH は、各 Pod の binding の 0.010〜0.015 秒後に1回と、1.7〜2.2 秒後に2回だった（[simulator-pod-writes.tsv](../../experiments/node-sim/results/kubelet-full/simulator-pod-writes.tsv)、[send-and-bindings.tsv](../../experiments/node-sim/results/kubelet-full/send-and-bindings.tsv)）。これを受けて kube-controller-manager の ReplicaSet と Deployment の status の更新も、自前で更新する案の4件と8件から、7件と12件に増えた。受入条件が並べるステップは binding までなので、これらはフェーズ1のトレースでは余分なステップになる。
- 最初に kubelet を起動したときは、CNI のプラグインの取得を含めて、Node の準備に 40.7 秒（kubectl wait で測った値）かかった。これはスクリプトの試し打ちの回で、その実行のディレクトリは run-all.sh の前に消したので、コミットしていない出力から読んだ値である。2回目からはプラグインが `/opt/cni/bin` に残るので、次の表の値になった。

### kubelet を動かして計測した値

| 値 | 結果 | 測り方 |
| --- | --- | --- |
| Node の準備にかかる時間 | 中央値 1.07 秒（0.95〜1.43 秒、5回）。kubelet の最初のリクエストからは中央値 1.18 秒（1.07〜1.62 秒）。kubectl wait で測ると中央値 2.47 秒。CNI のプラグインの取得を含む初回は 40.7 秒（コミットしていない出力から読んだ値） | 監査ログの Node の POST（kubelet の登録）から probe の binding の POST まで（[readiness.tsv](../../experiments/node-sim/results/readiness.tsv)）。Ready が False で登録してから True にするまでの約1秒を含む |
| メモリ（RSS） | kubelet、containerd、containerd-shim の合計で、送信の前 130.9 MiB、10分後 118.1 MiB | `ps -o rss=` の合計。送信の前の値は、probe の Pod を消した10秒後に読んだ |
| 模擬の処理の書き込み | Lease の Update 60件、Node の status の PATCH 2件、Pod の status の PATCH 10件、Event の作成9件、ServiceAccount のトークンの作成3件 | 送信から4つ目の Pod の割り当てまでの監査ログを userAgent（`kubelet/v1.36.0`）で数えた |
| 用意にかかった時間 | kubelet のビルド20秒、containerd の導入20秒。CNI のプラグインの取得は初回の 40.7 秒に含まれる（取得だけの時間は測っていない） | [build-times.txt](../../experiments/node-sim/results/build-times.txt)、[prepare-times.txt](../../experiments/node-sim/results/prepare-times.txt) |
| この案だけで要る準備 | containerd、iptables、CNI のプラグインと設定、root での実行、kubelet の証明書と CSR の承認、pause のイメージの取得（ネットワークが要る） | 試した手順から数えた |

## kubemark の hollow node を使う案（足した案）

参照先には、kubelet のコードをフェイクのコンテナランタイムで動かす kubemark の hollow node がある（[cmd/kubemark/app/hollow_node.go の kubelet の morph](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kubemark/app/hollow_node.go?plain=1#L202)）。containerd と CNI が要らず、参照先のソースからビルドできるので、kubelet を動かす案の手間を減らせる案として足した。ソースを読んだところで、次の理由から実機では試さなかった。

- hollow kubelet は待ち受けのアドレスを `0.0.0.0` に固定している（[hollow_kubelet.go](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/kubemark/hollow_kubelet.go?plain=1#L170)）。フラグで変えられるのはポートだけで、localhost だけで待ち受けるという決まりを、コードを変えずに守れない。
- 中身は本物の kubelet の同期の処理なので、binding のあとに Pod の status を書き換える（推測。フェイクのランタイムが Pod を起動したことにする）。トレースへの混ざり方は kubelet を動かす案と同じ側に入り、フェーズ1にとっての利点は KWOK の fast の Stage と変わらない。

## 共通の計測

すべての案で同じ手順を使う。

### 監査ログの用意

kube-apiserver を、すべてのリクエストを Metadata の水準で記録する監査の設定で起動する。

```bash
cat > ~/audit-policy.yaml <<EOF
apiVersion: audit.k8s.io/v1
kind: Policy
rules:
- level: Metadata
EOF
# kube-apiserver の起動のフラグに次の2つを足す
#   --audit-policy-file=$HOME/audit-policy.yaml
#   --audit-log-path=$HOME/kube-apiserver-audit.log
```

### Node の準備にかかる時間

Node を用意する前に Pod を1つ作っておき、Node を用意し始めた時刻から、その Pod に `spec.nodeName` が入るまでの時間を測る。kube-scheduler は Ready の condition を直接は見ないので、Ready になった時刻ではなく、実際に割り当てられた時刻で測る。

```bash
kubectl run probe --image=registry.k8s.io/pause:3.10 --restart=Never
T0=$(date +%s.%N)
# ここで各案の Node の用意を行う（KWOK を使う案では手順5、自前で更新する案では手順2、kubelet を動かす案では手順5）
kubectl wait --for=jsonpath='{.spec.nodeName}'=sim-node-0 pod/probe --timeout=300s
T1=$(date +%s.%N)
echo "ready: $(echo "$T1 - $T0" | bc) s"
kubectl delete pod probe
```

kubectl の起動と wait の監視の遅れが含まれるので、同じ手順を5回繰り返し、中央値を記録する。内訳は監査ログで、Node の POST、Node の status の書き込み、taint の削除（kube-controller-manager からの Node の PATCH か PUT）、binding の POST の `requestReceivedTimestamp` を並べて読む。

### Deployment の送信と放置

```bash
T_SEND=$(date -u +%Y-%m-%dT%H:%M:%SZ)
kubectl apply -f - <<EOF
apiVersion: apps/v1
kind: Deployment
metadata:
  name: sim-check
spec:
  replicas: 3
  selector:
    matchLabels: {app: sim-check}
  template:
    metadata:
      labels: {app: sim-check}
    spec:
      containers:
      - name: pause
        image: registry.k8s.io/pause:3.10
EOF
kubectl get pods -l app=sim-check -o wide
```

3つの Pod に `spec.nodeName` が入ることを確かめる。そのあと10分間（Node の監視の猶予50秒と toleration の300秒を超える長さ）待ち、次を確かめる。

```bash
kubectl get node sim-node-0 -o jsonpath='{.spec.taints}{"\n"}{.status.conditions[?(@.type=="Ready")].status}{"\n"}'
kubectl get pods -l app=sim-check -o wide
kubectl get events -A --field-selector reason=NodeNotReady
grep -E 'Node is unresponsive|Node is NotReady|Entering master disruption mode' ~/kube-controller-manager.log
```

taint が空、Ready が True、3つの Pod が残っていて、NodeNotReady のイベントと上のログが0件であることを期待する。最後に、Node の準備ができたあとで新しい Pod が割り当てられることも確かめるため、`kubectl scale deployment sim-check --replicas=4` を実行し、4つ目の Pod に `spec.nodeName` が入ることを見る。

### API リクエストの集計

送信の時刻 `T_SEND` から10分間の監査ログを、userAgent、動詞、リソース、サブリソースごとに数える。

```bash
jq -r --arg from "$T_SEND" '
  select(.stage == "ResponseComplete" and .requestReceivedTimestamp >= $from)
  | [(.userAgent | split(" ")[0]), .verb, .objectRef.resource, (.objectRef.subresource // "-"), (.objectRef.name // "-")]
  | @tsv' ~/kube-apiserver-audit.log | sort | uniq -c | sort -rn
```

このうち、Node の模擬の処理が出したもの（KWOK、Lease の更新のループ、kubelet）を分けて記録する。特に、送信した Deployment の Pod（`sim-check-` で始まる名前）への書き込みが模擬の処理から出ているかを見る。この書き込みがトレースに関連付けられる余分なステップになる。

実機では、上の `jq` を秒の精度の `T_SEND` で使うと、送信と同じ秒のリクエスト（最初の3回の binding を含む）が落ちた。`"…:43Z"` と `"…:43.401212Z"` を文字列で比べると、`.` が `Z` より小さいためである。記録した値は [summarize.sh](../../experiments/node-sim/summarize.sh) で数え直したものである。kubelet を動かす案のやり直しの回は、run-case.sh を直してマイクロ秒で記録した `T_SEND` と `T_END` で区切った。それより前の回は秒の精度しかないので、監査ログの kubectl の Deployment の POST から、4つ目の Pod の割り当てを確かめたあとの kubectl の Node の GET の直前までで区切った。送信の前の probe の削除と、`T_END` のあとの片付けは含まない。

### Node の準備にかかる時間の内訳

Node の準備にかかる時間は、案ごとの値の表では、監査ログの Node の POST から probe の binding の POST までで示す（[readiness.tsv](../../experiments/node-sim/results/readiness.tsv)）。`kubectl wait` で測った値は、kubectl の起動と wait の監視の遅れと、kubelet を動かす案では local-up-cluster.sh が kubelet の証明書の CSR を承認し終えるまでの待ちを含むので、参考として添える。初めは run-case.sh が result.txt に書いた `t0` から binding までで示していたが、`t0` の文字列を計算に使う値と別に `date` で取っていたため、kwok-fast-full の回では Node の POST より 0.665 秒後の時刻が記録されていた（原因は特定していない）。run-case.sh は同じ値から文字列を作るように直した。

KWOK と自前で更新する案では、Node の準備にかかる時間（0.96〜1.84 秒）のうち、Node の作成から taint が外れるまでは 0.02〜0.94 秒で、残りは kube-scheduler の待ちだった。

- probe の Pod は Node より先に作るので、一度割り当てに失敗する。失敗した Pod は、Node のイベントでキューに戻されたあとも、Pod ごとの待ち（初期値1秒、[defaults.go](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/apis/config/v1/defaults.go?plain=1#L161)）が終わるまで backoffQ に残る。backoffQ から activeQ への移し替えは1秒の区切りにそろえて行う（[Run](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/scheduling_queue.go?plain=1#L437)、[区切りの長さ](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/scheduler/backend/queue/backoff_queue.go?plain=1#L38)）。実機でも、probe の binding の `requestReceivedTimestamp` は11回中10回が秒の区切りの直後（`.002`〜`.010` 秒）だった。
- このため、この時間は Node の模擬の方式の差よりも kube-scheduler の待ちで決まる。Node を Deployment より先に用意すれば（[準備の順序](#準備の順序)）、この待ちはトレースに入らない。実機でも、Deployment の POST から3つ目の binding の POST までは、KWOK の node-only で 0.095 秒、fast で 0.024 秒、自前で更新する案で 0.031 秒、kubelet を動かす案で 0.029 秒だった（`results/<案>-full/send-and-bindings.tsv` の `requestReceivedTimestamp`）。
- kubelet を動かす案では、kubelet が Node を Ready が False で登録してから True にするまでの約1秒が加わる。その間に kube-scheduler の待ちが終わっていることがあり、5回中3回は、kube-controller-manager が taint を外した 0.004〜0.006 秒後に binding した。

## 選んだ案と理由

Node と Lease を自前で更新する案を選ぶ。kaidoku-dev の中に、[selfsim](../../experiments/node-sim/selfsim/main.go) と同じ処理（Ready の condition と allocatable を持った Node の作成、Lease の作成と10秒ごとの更新）を client-go で実装する。KWOK を Node の Stage だけで使う案は、要件と計測した値ではほぼ同じだが、保守の手間で次点とする。kubelet を動かす案はフェーズ2に回す。kubemark の hollow node は使わない。

### 比べた結果

| 基準 | 自前で更新する | KWOK（node-only） | KWOK（fast） | kubelet を動かす |
| --- | --- | --- | --- | --- |
| binding の POST まで進む | 進む | 進む | 進む | 進む（iptables が要る） |
| 10分後も Ready、taint なし、4つ目も割り当て | 満たす | 満たす | 満たす | 満たす |
| 送信したデータの Pod への模擬の処理の書き込み | 0件 | 0件 | status の PATCH 4件 | status の PATCH 10件、Event 9件 |
| 模擬の処理の書き込み（送信から約10分20秒） | Lease の Update 62件 | Lease の Update 61件、Node の status の PATCH 1件 | node-only の分と Pod の status の PATCH 4件 | Lease 60件、Node の status 2件、Pod と Event など22件 |
| Node の準備にかかる時間（中央値） | 1.65 秒 | 1.28 秒 | 1.83 秒（1回） | 1.07 秒（初回 40.7 秒） |
| メモリ（RSS、10分後） | 35.4 MiB（単独のプロセス） | 27.0 MiB | 28.8 MiB | 118.1 MiB（kubelet、containerd、shim） |
| 導入するもの | なし（client-go は kaidoku-dev の依存） | KWOK のバイナリと Stage の定義 | 同じ | containerd、iptables、CNI、root、証明書 |
| 書くもの | Go で146行 | 設定145行（取得したものをつなぐ） | 設定292行 | 起動の手順（local-up-cluster.sh の kubelet の部分） |

### 理由

- 要件: 自前で更新する案と KWOK の node-only は、どちらも3つの点（binding まで進む、10分後も割り当て可能、模擬の処理が送信したデータの Pod に書き込まない）を満たした。KWOK の fast と kubelet を動かす案は、binding のあとに送信したデータの Pod の status を書き換え、ReplicaSet と Deployment の status の更新も増やす。受入条件のトレースが binding で終わらなくなるので、フェーズ1には合わない。
- 計測した値: Node の準備にかかる時間は、どの案も 1〜2 秒で、差は kube-scheduler の待ち（1秒の区切り）の中に収まる。Node は Deployment より先に用意するので、送信のトレースには影響しない。模擬の処理の書き込みの件数は、自前で更新する案（62件）と KWOK の node-only（62件）で同じである。違いは種類で、自前で更新する案は Lease の Update だけ、KWOK の node-only はこれに加えて Node の status の PATCH が10〜20分に1回入る。トレースから除く書き込みの種類が1つで済むのは、自前で更新する案である。メモリは KWOK が少し小さいが、selfsim は単独のプロセスとして測った値で、kaidoku-dev に組み込めば client-go を共有する。
- 実装と保守の手間: 自前で更新する案は、追加のツールがなく、書く量は Go で150行ほどである。KWOK は、バイナリの取得とバージョンの固定、Stage の定義の管理に加え、試行で、設定ファイルの先頭に KwokConfiguration を置くと起動に失敗し、Node が初期化されないまま、作成の 61.2 秒後に Unknown になった。Stage を組み込んでいない点も含め、公式ドキュメントとソースの動きの違いをバージョンごとに確かめる必要がある。参照先のバージョンを上げるときに KWOK のバージョンとの組み合わせも確かめる必要がある。自前で更新する案の保守では、参照先のバージョンを上げるときに [Kubernetes v1.36.0 のソースで確かめたこと](#kubernetes-v1360-のソースで確かめたこと)の各箇所（node lifecycle controller の Lease の扱い、TaintNodesByCondition、kube-scheduler の Filter）を読み直す。KWOK を使っても、同じ仕組みに頼る点は変わらない。
- 下調べで一番の不確かな点としていた「Lease の更新だけで、10分を超えて Node が割り当て可能なまま保たれるか」は、自前で更新する案と KWOK の node-only の両方で成り立った。Lease の更新を止めると 50.5 秒で Ready が Unknown になり、新しい Pod の割り当てが止まるので、実装では更新の失敗をログに出し、UI にも出せるようにする。

### 実装と後の実験への申し送り

- Node を Deployment より先に用意し、Node と Lease の作成はクラスタの起動の一部にする（[準備の順序](#準備の順序)）。etcd のデータを初期化したときも作り直す。
- kubelet がいないので、Node に割り当てられた Pod を削除すると `deletionTimestamp` が付いたまま残る。送信したデータを消して作り直す操作を足すときは、強制削除が要る。
- local-up-cluster.sh のデフォルトでは leader election が無効（`LEADER_ELECT=false`）で、kube-controller-manager と kube-scheduler の Lease の更新は起きない。kube-apiserver の Lease（`apiserver-…`）の更新は10秒ごとに起きる。リースの実験（#6）では、この起動の引数を前提にするかを決める。
- kube-scheduler は、割り当てに失敗した Pod を1秒の区切りで戻す。キューの実験（#4）で、Node を後から用意すると、トレースに失敗と再試行が入ることを確かめられる。
- 実験用のマシン `kaidoku-exp` には iptables を入れた。kubelet を動かすフェーズ2の準備では、iptables を実行環境の用意に含める。
