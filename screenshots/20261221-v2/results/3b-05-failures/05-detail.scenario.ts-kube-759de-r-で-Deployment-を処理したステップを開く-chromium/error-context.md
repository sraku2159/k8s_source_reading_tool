# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: 05-detail.scenario.ts >> kube-controller-manager で Deployment を処理したステップを開く
- Location: scenarios/05-detail.scenario.ts:187:1

# Error details

```
Error: expect(locator).toBeVisible() failed

Locator: getByRole('heading', { name: 'ステップ s34', exact: true })
Expected: visible
Timeout: 30000ms
Error: element(s) not found

Call log:
  - Expect "toBeVisible" getByRole('heading', { name: 'ステップ s34', exact: true }) with timeout 30000ms
  - waiting for getByRole('heading', { name: 'ステップ s34', exact: true })

```

```yaml
- banner:
  - button "メニューを畳む" [expanded]
  - link "kaidoku-dev":
    - /url: /
  - button "操作の一覧を開く"
  - combobox "色調":
    - option "青みの灰色" [selected]
    - option "灰色"
    - option "暖かい灰色"
    - option "緑がかった灰色"
  - img
  - radiogroup "画面の色":
    - radio "OS に合わせる"
    - text: OS に合わせる
    - radio "明るい"
    - text: 明るい
    - radio "暗い" [checked]
    - text: 暗い
- navigation "ページ":
  - group "ゴール":
    - link "ゴールの一覧":
      - /url: /goals
    - link "データの送信":
      - /url: /submit
    - link "トレース":
      - /url: /traces
    - link "詳しく記録する関数":
      - /url: /detailed-functions
  - group "クラスタ":
    - link "全体図":
      - /url: /
- main:
  - navigation "ゴール":
    - link "読むトレースを選ぶ":
      - /url: /traces
    - text: ›
    - link "トレース 20261221T050110.116Z-6f32bb20fc27 を読む":
      - /url: /traces/20261221T050110.116Z-6f32bb20fc27
    - text: ID s34 のステップを調べる
  - heading "トレース 20261221T050110.116Z-6f32bb20fc27" [level=1]
  - paragraph:
    - text: apps/v1 Deployment default/detail-sync-mxwt4mza の作成 ・
    - time: 2026-12-21 14:01:10
  - text: 完了
  - time: 2026-12-21 14:03:13
  - paragraph: 送信したデータに関係しない処理 1002 件を隠しています。
  - button "関係しない処理も出す"
  - list "ステップ":
    - listitem "ステップ 27":
      - text: "27."
      - time: 14:01:13.433
      - link "etcd":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s27
      - code: go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn
    - listitem "ステップ 28":
      - text: "28."
      - time: 14:01:13.435
      - link "etcd":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s28
      - code: go.etcd.io/etcd/server/v3/storage/mvcc.(*storeTxnWrite).put
    - listitem "ステップ 29":
      - text: "29."
      - time: 14:01:13.435
      - link "kube-apiserver":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s29
      - code: go.etcd.io/etcd/client/v3/kubernetes.Client.OptimisticPut
    - listitem "ステップ 30":
      - text: "30."
      - time: 14:01:13.437
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s30
      - code: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).addDeployment
    - listitem "ステップ 31":
      - text: "31."
      - time: 14:01:13.437
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s31
      - code: k8s.io/client-go/util/workqueue.(*delayingType[string]).Add
      - text: 繰り返し 1/9 回目
    - listitem "ステップ 32":
      - text: "32."
      - time: 14:01:13.437
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s32
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Add
      - text: 繰り返し 1/8 回目
    - listitem "ステップ 33":
      - text: "33."
      - time: 14:01:13.437
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s33
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Add
      - text: 繰り返し 1/4 回目
    - listitem "ステップ 34":
      - text: "34."
      - time: 14:01:13.437
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s34
      - code: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment
      - text: 繰り返し 1/8 回目
    - listitem "ステップ 35":
      - text: "35."
      - time: 14:01:13.437
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s35
      - code: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment
      - text: 繰り返し 1/8 回目
    - listitem "ステップ 36":
      - text: "36."
      - time: 14:01:13.435
      - link "etcd":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s36
      - code: go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn
    - listitem "ステップ 37":
      - text: "37."
      - time: 14:01:13.435
      - link "etcd":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s37
      - code: go.etcd.io/etcd/server/v3/etcdserver/api/v3rpc.(*serverWatchStream).sendLoop
    - listitem "ステップ 38":
      - text: "38."
      - time: 14:01:13.435
      - link "kube-apiserver":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s38
      - code: k8s.io/apiserver/pkg/storage/etcd3.parseEvent
    - listitem "ステップ 39":
      - text: "39."
      - time: 14:01:13.448
      - link "etcd":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s39
      - code: go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn
    - listitem "ステップ 40":
      - text: "40."
      - time: 14:01:13.451
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s40
      - code: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).getNewReplicaSet
    - listitem "ステップ 41":
      - text: "41."
      - time: 14:01:13.450
      - link "kube-apiserver":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s41
      - code: go.etcd.io/etcd/client/v3/kubernetes.Client.OptimisticPut
    - listitem "ステップ 42":
      - text: "42."
      - time: 14:01:13.450
      - link "etcd":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s42
      - code: go.etcd.io/etcd/server/v3/storage/mvcc.(*storeTxnWrite).put
    - listitem "ステップ 43":
      - text: "43."
      - time: 14:01:13.450
      - link "kube-apiserver":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s43
      - code: k8s.io/apiserver/pkg/storage/etcd3.parseEvent
    - listitem "ステップ 44":
      - text: "44."
      - time: 14:01:13.450
      - link "etcd":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s44
      - code: go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn
    - listitem "ステップ 45":
      - text: "45."
      - time: 14:01:13.450
      - link "etcd":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s45
      - code: go.etcd.io/etcd/server/v3/etcdserver/api/v3rpc.(*serverWatchStream).sendLoop
    - listitem "ステップ 47":
      - text: "47."
      - time: 14:01:13.456
      - link "etcd":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s47
      - code: go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn
    - listitem "ステップ 48":
      - text: "48."
      - time: 14:01:13.452
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s48
      - code: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).addReplicaSet
    - listitem "ステップ 49":
      - text: "49."
      - time: 14:01:13.452
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s49
      - code: k8s.io/client-go/util/workqueue.(*delayingType[string]).Add
      - text: まとまり 1（2 件） 繰り返し 2/9 回目
    - listitem "ステップ 50":
      - text: "50."
      - time: 14:01:13.452
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s50
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Add
      - text: 繰り返し 2/8 回目
    - listitem "ステップ 51":
      - text: "51."
      - time: 14:01:13.452
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s51
      - code: k8s.io/kubernetes/pkg/controller/replicaset.(*ReplicaSetController).addRS
    - listitem "ステップ 52":
      - text: "52."
      - time: 14:01:13.452
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s52
      - code: k8s.io/client-go/util/workqueue.(*delayingType[string]).Add
      - text: 繰り返し 1/7 回目
    - listitem "ステップ 53":
      - text: "53."
      - time: 14:01:13.452
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s53
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Add
      - text: 繰り返し 1/5 回目
    - listitem "ステップ 54":
      - text: "54."
      - time: 14:01:13.452
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s54
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Add
      - text: 繰り返し 1/3 回目
    - listitem "ステップ 55":
      - text: "55."
      - time: 14:01:13.452
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s55
      - code: k8s.io/kubernetes/pkg/controller/replicaset.(*ReplicaSetController).syncReplicaSet
      - text: 繰り返し 1/5 回目
    - listitem "ステップ 56":
      - text: "56."
      - time: 14:01:13.452
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s56
      - code: k8s.io/kubernetes/pkg/controller/replicaset.(*ReplicaSetController).syncReplicaSet
      - text: 繰り返し 1/5 回目
    - listitem "ステップ 57":
      - text: "57."
      - time: 14:01:13.452
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s57
      - code: k8s.io/kubernetes/pkg/controller.RealPodControl.createPods
    - listitem "ステップ 59":
      - text: "59."
      - time: 14:01:13.460
      - link "kube-apiserver":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s59
      - code: k8s.io/apiserver/pkg/storage/etcd3.parseEvent
    - listitem "ステップ 60":
      - text: "60."
      - time: 14:01:13.461
      - link "kube-apiserver":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s60
      - code: go.etcd.io/etcd/client/v3/kubernetes.Client.OptimisticPut
    - listitem "ステップ 61":
      - text: "61."
      - time: 14:01:13.461
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s61
      - code: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).updateDeployment
      - text: 繰り返し 1/4 回目
    - listitem "ステップ 62":
      - text: "62."
      - time: 14:01:13.461
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s62
      - code: k8s.io/client-go/util/workqueue.(*delayingType[string]).Add
      - text: まとまり 1（2 件） 繰り返し 3/9 回目
    - listitem "ステップ 64":
      - text: "64."
      - time: 14:01:13.461
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s64
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Add
      - text: 繰り返し 1/2 回目
    - listitem "ステップ 65":
      - text: "65."
      - time: 14:01:13.465
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s65
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Done
      - text: 繰り返し 1/4 回目
    - listitem "ステップ 67":
      - text: "67."
      - time: 14:01:13.465
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s67
      - code: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment
      - text: 繰り返し 2/8 回目
    - listitem "ステップ 68":
      - text: "68."
      - time: 14:01:13.460
      - link "etcd":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s68
      - code: go.etcd.io/etcd/server/v3/storage/mvcc.(*storeTxnWrite).put
    - listitem "ステップ 69":
      - text: "69."
      - time: 14:01:13.465
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s69
      - code: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment
      - text: 繰り返し 2/8 回目
    - listitem "ステップ 70":
      - text: "70."
      - time: 14:01:13.460
      - link "etcd":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s70
      - code: go.etcd.io/etcd/server/v3/etcdserver/api/v3rpc.(*serverWatchStream).sendLoop
    - listitem "ステップ 71":
      - text: "71."
      - time: 14:01:13.461
      - link "etcd":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s71
      - code: go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn
    - listitem "ステップ 72":
      - text: "72."
      - time: 14:01:13.472
      - link "kube-scheduler":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s72
      - code: k8s.io/kubernetes/pkg/scheduler.(*Scheduler).addPodToSchedulingQueue
    - listitem "ステップ 73":
      - text: "73."
      - time: 14:01:13.472
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s73
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Add
      - text: 繰り返し 3/8 回目
    - listitem "ステップ 74":
      - text: "74."
      - time: 14:01:13.472
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s74
      - code: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).updateDeployment
      - text: 繰り返し 2/4 回目
    - listitem "ステップ 75":
      - text: "75."
      - time: 14:01:13.472
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s75
      - code: k8s.io/client-go/util/workqueue.(*delayingType[string]).Add
      - text: 繰り返し 4/9 回目
    - listitem "ステップ 76":
      - text: "76."
      - time: 14:01:13.466
      - link "etcd":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s76
      - code: go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn
    - listitem "ステップ 77":
      - text: "77."
      - time: 14:01:13.472
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s77
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Add
      - text: 繰り返し 2/2 回目
    - listitem "ステップ 78":
      - text: "78."
      - time: 14:01:13.468
      - link "etcd":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s78
      - code: go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn
    - listitem "ステップ 79":
      - text: "79."
      - time: 14:01:13.472
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s79
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Done
      - text: 繰り返し 2/4 回目
    - listitem "ステップ 80":
      - text: "80."
      - time: 14:01:13.468
      - link "kube-apiserver":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s80
      - code: go.etcd.io/etcd/client/v3/kubernetes.Client.OptimisticPut
    - listitem "ステップ 81":
      - text: "81."
      - time: 14:01:13.468
      - link "etcd":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s81
      - code: go.etcd.io/etcd/server/v3/storage/mvcc.(*storeTxnWrite).put
    - listitem "ステップ 82":
      - text: "82."
      - time: 14:01:13.472
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s82
      - code: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment
      - text: 繰り返し 3/8 回目
    - listitem "ステップ 83":
      - text: "83."
      - time: 14:01:13.469
      - link "kube-apiserver":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s83
      - code: k8s.io/apiserver/pkg/storage/etcd3.parseEvent
    - listitem "ステップ 84":
      - text: "84."
      - time: 14:01:13.468
      - link "etcd":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s84
      - code: go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn
    - listitem "ステップ 85":
      - text: "85."
      - time: 14:01:13.472
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s85
      - code: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment
      - text: 繰り返し 3/8 回目
    - listitem "ステップ 86":
      - text: "86."
      - time: 14:01:13.471
      - link "kube-apiserver":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s86
      - code: k8s.io/apiserver/pkg/storage/etcd3.parseEvent
    - listitem "ステップ 87":
      - text: "87."
      - time: 14:01:13.468
      - link "etcd":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s87
      - code: go.etcd.io/etcd/server/v3/etcdserver/api/v3rpc.(*serverWatchStream).sendLoop
    - listitem "ステップ 88":
      - text: "88."
      - time: 14:01:13.472
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s88
      - code: k8s.io/kubernetes/pkg/controller/util/consistency.(*RealConsistencyStore).WroteAt
    - listitem "ステップ 89":
      - text: "89."
      - time: 14:01:13.471
      - link "kube-apiserver":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s89
      - code: go.etcd.io/etcd/client/v3/kubernetes.Client.OptimisticPut
    - listitem "ステップ 90":
      - text: "90."
      - time: 14:01:13.469
      - link "etcd":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s90
      - code: go.etcd.io/etcd/server/v3/storage/mvcc.(*storeTxnWrite).put
    - listitem "ステップ 91":
      - text: "91."
      - time: 14:01:13.473
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s91
      - code: k8s.io/kubernetes/pkg/controller/replicaset.(*ReplicaSetController).addPod
    - listitem "ステップ 92":
      - text: "92."
      - time: 14:01:13.470
      - link "etcd":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s92
      - code: go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn
    - listitem "ステップ 93":
      - text: "93."
      - time: 14:01:13.473
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s93
      - code: k8s.io/kubernetes/pkg/controller/replicaset.(*ReplicaSetController).addPod
    - listitem "ステップ 94":
      - text: "94."
      - time: 14:01:13.470
      - link "etcd":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s94
      - code: go.etcd.io/etcd/server/v3/etcdserver/api/v3rpc.(*serverWatchStream).sendLoop
    - listitem "ステップ 95":
      - text: "95."
      - time: 14:01:13.473
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s95
      - code: k8s.io/client-go/util/workqueue.(*delayingType[string]).Add
      - text: まとまり 2（2 件） 繰り返し 2/7 回目
    - listitem "ステップ 97":
      - text: "97."
      - time: 14:01:13.473
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s97
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Add
      - text: 繰り返し 2/5 回目
    - listitem "ステップ 99":
      - text: "99."
      - time: 14:01:13.480
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s99
      - code: k8s.io/client-go/util/workqueue.(*delayingType[string]).Add
      - text: まとまり 2（2 件） 繰り返し 3/7 回目
    - listitem "ステップ 100":
      - text: "100."
      - time: 14:01:13.480
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s100
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Add
      - text: 繰り返し 1/2 回目
    - listitem "ステップ 101":
      - text: "101."
      - time: 14:01:13.480
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s101
      - code: k8s.io/client-go/util/workqueue.(*delayingType[string]).Add
      - text: 繰り返し 5/9 回目
    - listitem "ステップ 102":
      - text: "102."
      - time: 14:01:13.480
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s102
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Add
      - text: 繰り返し 4/8 回目
    - listitem "ステップ 103":
      - text: "103."
      - time: 14:01:13.480
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s103
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Add
      - text: 繰り返し 2/4 回目
    - listitem "ステップ 104":
      - text: "104."
      - time: 14:01:13.480
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s104
      - code: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment
      - text: 繰り返し 4/8 回目
    - listitem "ステップ 106":
      - text: "106."
      - time: 14:01:13.480
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s106
      - code: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment
      - text: 繰り返し 4/8 回目
    - listitem "ステップ 108":
      - text: "108."
      - time: 14:01:13.481
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s108
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Done
      - text: 繰り返し 1/2 回目
    - listitem "ステップ 109":
      - text: "109."
      - time: 14:01:13.476
      - link "kube-scheduler":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s109
      - code: k8s.io/kubernetes/pkg/scheduler.(*Scheduler).scheduleOnePod
    - listitem "ステップ 110":
      - text: "110."
      - time: 14:01:13.476
      - link "kube-scheduler":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s110
      - code: k8s.io/kubernetes/pkg/scheduler.(*Scheduler).schedulingCycle
    - listitem "ステップ 111":
      - text: "111."
      - time: 14:01:13.481
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s111
      - code: k8s.io/kubernetes/pkg/controller/replicaset.(*ReplicaSetController).syncReplicaSet
      - text: 繰り返し 2/5 回目
    - listitem "ステップ 112":
      - text: "112."
      - time: 14:01:13.476
      - link "kube-scheduler":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s112
      - code: k8s.io/kubernetes/pkg/scheduler.(*Scheduler).assume
    - listitem "ステップ 115":
      - text: "115."
      - time: 14:01:13.481
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s115
      - code: k8s.io/kubernetes/pkg/controller/replicaset.(*ReplicaSetController).syncReplicaSet
      - text: 繰り返し 2/5 回目
    - listitem "ステップ 116":
      - text: "116."
      - time: 14:01:13.477
      - link "kube-scheduler":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s116
      - code: k8s.io/kubernetes/pkg/scheduler.(*Scheduler).runBindingCycle
    - listitem "ステップ 119":
      - text: "119."
      - time: 14:01:13.477
      - link "kube-scheduler":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s119
      - code: k8s.io/kubernetes/pkg/scheduler.(*Scheduler).bindingCycle
    - listitem "ステップ 122":
      - text: "122."
      - time: 14:01:13.477
      - link "kube-scheduler":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s122
      - code: k8s.io/kubernetes/pkg/scheduler.(*Scheduler).bind
    - listitem "ステップ 125":
      - text: "125."
      - time: 14:01:13.477
      - link "kube-scheduler":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s125
      - code: k8s.io/kubernetes/pkg/scheduler/framework/plugins/defaultbinder.DefaultBinder.Bind
    - listitem "ステップ 129":
      - text: "129."
      - time: 14:01:13.484
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s129
      - code: k8s.io/client-go/util/workqueue.(*delayingType[string]).Add
      - text: まとまり 3（2 件） 繰り返し 4/7 回目
    - listitem "ステップ 132":
      - text: "132."
      - time: 14:01:13.484
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s132
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Add
      - text: 繰り返し 3/5 回目
    - listitem "ステップ 135":
      - text: "135."
      - time: 14:01:13.485
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s135
      - code: k8s.io/client-go/util/workqueue.(*delayingType[string]).Add
      - text: まとまり 3（2 件） 繰り返し 5/7 回目
    - listitem "ステップ 138":
      - text: "138."
      - time: 14:01:13.485
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s138
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Add
      - text: 繰り返し 2/2 回目
    - listitem "ステップ 140":
      - text: "140."
      - time: 14:01:13.485
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s140
      - code: k8s.io/client-go/util/workqueue.(*delayingType[string]).Add
      - text: 繰り返し 6/9 回目
    - listitem "ステップ 142":
      - text: "142."
      - time: 14:01:13.485
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s142
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Add
      - text: 繰り返し 5/8 回目
    - listitem "ステップ 144":
      - text: "144."
      - time: 14:01:13.485
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s144
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Add
      - text: 繰り返し 3/4 回目
    - listitem "ステップ 145":
      - text: "145."
      - time: 14:01:13.485
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s145
      - code: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment
      - text: 繰り返し 5/8 回目
    - listitem "ステップ 146":
      - text: "146."
      - time: 14:01:13.485
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s146
      - code: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment
      - text: 繰り返し 5/8 回目
    - listitem "ステップ 148":
      - text: "148."
      - time: 14:01:13.485
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s148
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Done
      - text: 繰り返し 2/2 回目
    - listitem "ステップ 150":
      - text: "150."
      - time: 14:01:13.490
      - link "etcd":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s150
      - code: go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn
    - listitem "ステップ 153":
      - text: "153."
      - time: 14:01:13.485
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s153
      - code: k8s.io/kubernetes/pkg/controller/replicaset.(*ReplicaSetController).syncReplicaSet
      - text: 繰り返し 3/5 回目
    - listitem "ステップ 154":
      - text: "154."
      - time: 14:01:13.485
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s154
      - code: k8s.io/kubernetes/pkg/controller/replicaset.(*ReplicaSetController).syncReplicaSet
      - text: 繰り返し 3/5 回目
    - listitem "ステップ 156":
      - text: "156."
      - time: 14:01:13.496
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s156
      - code: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).updateDeployment
      - text: 繰り返し 3/4 回目
    - listitem "ステップ 157":
      - text: "157."
      - time: 14:01:13.496
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s157
      - code: k8s.io/client-go/util/workqueue.(*delayingType[string]).Add
      - text: 繰り返し 7/9 回目
    - listitem "ステップ 158":
      - text: "158."
      - time: 14:01:13.496
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s158
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Add
      - text: 繰り返し 6/8 回目
    - listitem "ステップ 159":
      - text: "159."
      - time: 14:01:13.496
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s159
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Done
      - text: 繰り返し 3/4 回目
    - listitem "ステップ 160":
      - text: "160."
      - time: 14:01:13.495
      - link "etcd":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s160
      - code: go.etcd.io/etcd/server/v3/storage/mvcc.(*storeTxnWrite).put
    - listitem "ステップ 161":
      - text: "161."
      - time: 14:01:13.496
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s161
      - code: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment
      - text: 繰り返し 6/8 回目
    - listitem "ステップ 162":
      - text: "162."
      - time: 14:01:13.495
      - link "etcd":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s162
      - code: go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn
    - listitem "ステップ 163":
      - text: "163."
      - time: 14:01:13.496
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s163
      - code: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment
      - text: 繰り返し 6/8 回目
    - listitem "ステップ 164":
      - text: "164."
      - time: 14:01:13.495
      - link "etcd":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s164
      - code: go.etcd.io/etcd/server/v3/etcdserver/api/v3rpc.(*serverWatchStream).sendLoop
    - listitem "ステップ 165":
      - text: "165."
      - time: 14:01:13.495
      - link "kube-apiserver":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s165
      - code: go.etcd.io/etcd/client/v3/kubernetes.Client.OptimisticPut
    - listitem "ステップ 166":
      - text: "166."
      - time: 14:01:13.495
      - link "kube-apiserver":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s166
      - code: k8s.io/apiserver/pkg/storage/etcd3.parseEvent
    - listitem "ステップ 185":
      - text: "185."
      - time: 14:01:16.545
      - link "kube-apiserver":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s185
      - code: k8s.io/kubernetes/pkg/registry/core/pod.podStatusStrategy.PrepareForUpdate
    - listitem "ステップ 192":
      - text: "192."
      - time: 14:01:16.553
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s192
      - code: k8s.io/client-go/util/workqueue.(*delayingType[string]).Add
      - text: 繰り返し 6/7 回目
    - listitem "ステップ 193":
      - text: "193."
      - time: 14:01:16.553
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s193
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Add
      - text: 繰り返し 4/5 回目
    - listitem "ステップ 196":
      - text: "196."
      - time: 14:01:16.561
      - link "kube-apiserver":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s196
      - code: k8s.io/apiserver/pkg/storage/etcd3.parseEvent
    - listitem "ステップ 198":
      - text: "198."
      - time: 14:01:16.553
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s198
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Add
      - text: 繰り返し 2/3 回目
    - listitem "ステップ 199":
      - text: "199."
      - time: 14:01:16.561
      - link "kube-apiserver":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s199
      - code: go.etcd.io/etcd/client/v3/kubernetes.Client.OptimisticPut
    - listitem "ステップ 201":
      - text: "201."
      - time: 14:01:16.553
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s201
      - code: k8s.io/kubernetes/pkg/controller/replicaset.(*ReplicaSetController).syncReplicaSet
      - text: 繰り返し 4/5 回目
    - listitem "ステップ 202":
      - text: "202."
      - time: 14:01:16.553
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s202
      - code: k8s.io/kubernetes/pkg/controller/replicaset.(*ReplicaSetController).syncReplicaSet
      - text: 繰り返し 4/5 回目
    - listitem "ステップ 204":
      - text: "204."
      - time: 14:01:16.557
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s204
      - code: k8s.io/client-go/util/workqueue.(*delayingType[string]).Add
      - text: 繰り返し 8/9 回目
    - listitem "ステップ 206":
      - text: "206."
      - time: 14:01:16.557
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s206
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Add
      - text: 繰り返し 7/8 回目
    - listitem "ステップ 207":
      - text: "207."
      - time: 14:01:16.559
      - link "etcd":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s207
      - code: go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn
    - listitem "ステップ 208":
      - text: "208."
      - time: 14:01:16.557
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s208
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Add
      - text: 繰り返し 4/4 回目
    - listitem "ステップ 209":
      - text: "209."
      - time: 14:01:16.560
      - link "etcd":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s209
      - code: go.etcd.io/etcd/server/v3/storage/mvcc.(*storeTxnWrite).put
    - listitem "ステップ 211":
      - text: "211."
      - time: 14:01:16.560
      - link "etcd":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s211
      - code: go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn
    - listitem "ステップ 212":
      - text: "212."
      - time: 14:01:16.557
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s212
      - code: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment
      - text: 繰り返し 7/8 回目
    - listitem "ステップ 213":
      - text: "213."
      - time: 14:01:16.561
      - link "etcd":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s213
      - code: go.etcd.io/etcd/server/v3/etcdserver/api/v3rpc.(*serverWatchStream).sendLoop
    - listitem "ステップ 214":
      - text: "214."
      - time: 14:01:16.557
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s214
      - code: k8s.io/client-go/util/workqueue.(*delayingType[string]).Add
      - text: 繰り返し 7/7 回目
    - listitem "ステップ 215":
      - text: "215."
      - time: 14:01:16.557
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s215
      - code: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment
      - text: 繰り返し 7/8 回目
    - listitem "ステップ 216":
      - text: "216."
      - time: 14:01:16.557
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s216
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Add
      - text: 繰り返し 5/5 回目
    - listitem "ステップ 217":
      - text: "217."
      - time: 14:01:16.557
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s217
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Add
      - text: 繰り返し 3/3 回目
    - listitem "ステップ 218":
      - text: "218."
      - time: 14:01:16.557
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s218
      - code: k8s.io/kubernetes/pkg/controller/replicaset.(*ReplicaSetController).syncReplicaSet
      - text: 繰り返し 5/5 回目
    - listitem "ステップ 219":
      - text: "219."
      - time: 14:01:16.557
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s219
      - code: k8s.io/kubernetes/pkg/controller/replicaset.(*ReplicaSetController).syncReplicaSet
      - text: 繰り返し 5/5 回目
    - listitem "ステップ 221":
      - text: "221."
      - time: 14:01:16.561
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s221
      - code: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).updateDeployment
      - text: 繰り返し 4/4 回目
    - listitem "ステップ 222":
      - text: "222."
      - time: 14:01:16.561
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s222
      - code: k8s.io/client-go/util/workqueue.(*delayingType[string]).Add
      - text: 繰り返し 9/9 回目
    - listitem "ステップ 223":
      - text: "223."
      - time: 14:01:16.561
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s223
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Add
      - text: 繰り返し 8/8 回目
    - listitem "ステップ 224":
      - text: "224."
      - time: 14:01:16.561
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s224
      - code: k8s.io/client-go/util/workqueue.(*Typed[string]).Done
      - text: 繰り返し 4/4 回目
    - listitem "ステップ 225":
      - text: "225."
      - time: 14:01:16.561
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s225
      - code: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment
      - text: 繰り返し 8/8 回目
    - listitem "ステップ 226":
      - text: "226."
      - time: 14:01:16.561
      - link "kube-controller-manager":
        - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s226
      - code: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment
      - text: 繰り返し 8/8 回目
  - region "1回の処理にまとまったステップ":
    - heading "1回の処理にまとまったステップ" [level=2]
    - list:
      - listitem: "まとまり 1: ステップ 49、62 の 2 件を、workqueue が1回で処理しました（workqueue-key=kube-controller-manager/default/detail-sync-mxwt4mza）"
      - listitem: "まとまり 2: ステップ 95、99 の 2 件を、workqueue が1回で処理しました（workqueue-key=kube-controller-manager/default/detail-sync-mxwt4mza-76cd856d5）"
      - listitem: "まとまり 3: ステップ 129、135 の 2 件を、workqueue が1回で処理しました（workqueue-key=kube-controller-manager/default/detail-sync-mxwt4mza-76cd856d5）"
  - region "繰り返したステップ":
    - heading "繰り返したステップ" [level=2]
    - list:
      - listitem: "kube-controller-manager の kcm-workqueue-add: 9 回（ステップ 31、49、62、75、101、140、157、204、222）"
      - listitem: "kube-controller-manager の kcm-workqueue-insert: 8 回（ステップ 32、50、73、102、142、158、206、223）"
      - listitem: "kube-controller-manager の kcm-workqueue-push: 4 回（ステップ 33、103、144、208）"
      - listitem: "kube-controller-manager の kcm-deployment-sync: 8 回（ステップ 34、67、82、104、145、161、212、225）"
      - listitem: "kube-controller-manager の kcm-deployment-sync-got: 8 回（ステップ 35、69、85、106、146、163、215、226）"
      - listitem: "kube-controller-manager の kcm-workqueue-add: 7 回（ステップ 52、95、99、129、135、192、214）"
      - listitem: "kube-controller-manager の kcm-workqueue-insert: 5 回（ステップ 53、97、132、193、216）"
      - listitem: "kube-controller-manager の kcm-workqueue-push: 3 回（ステップ 54、198、217）"
      - listitem: "kube-controller-manager の kcm-replicaset-sync: 5 回（ステップ 55、111、153、201、218）"
      - listitem: "kube-controller-manager の kcm-replicaset-sync-got: 5 回（ステップ 56、115、154、202、219）"
      - listitem: "kube-controller-manager の kcm-deployment-update-event: 4 回（ステップ 61、74、156、221）"
      - listitem: "kube-controller-manager の kcm-workqueue-merged: 2 回（ステップ 64、77）"
      - listitem: "kube-controller-manager の kcm-workqueue-requeue: 4 回（ステップ 65、79、159、224）"
      - listitem: "kube-controller-manager の kcm-workqueue-merged: 2 回（ステップ 100、138）"
      - listitem: "kube-controller-manager の kcm-workqueue-requeue: 2 回（ステップ 108、148）"
  - region "関連付けられなかった処理":
    - heading "関連付けられなかった処理" [level=2]
    - list:
      - listitem "ステップ 96":
        - text: "96."
        - time: 14:01:13.474
        - link "etcd":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s96
        - code: go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn
      - listitem "ステップ 98":
        - text: "98."
        - time: 14:01:13.475
        - link "etcd":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s98
        - code: go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn
      - listitem "ステップ 105":
        - text: "105."
        - time: 14:01:13.475
        - link "etcd":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s105
        - code: go.etcd.io/etcd/server/v3/storage/mvcc.(*storeTxnWrite).put
      - listitem "ステップ 107":
        - text: "107."
        - time: 14:01:13.481
        - link "kube-controller-manager":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s107
        - code: k8s.io/kubernetes/pkg/controller/util/consistency.(*RealConsistencyStore).WroteAt
      - listitem "ステップ 113":
        - text: "113."
        - time: 14:01:13.476
        - link "etcd":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s113
        - code: go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn
      - listitem "ステップ 114":
        - text: "114."
        - time: 14:01:13.476
        - link "kube-apiserver":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s114
        - code: go.etcd.io/etcd/client/v3/kubernetes.Client.OptimisticPut
      - listitem "ステップ 117":
        - text: "117."
        - time: 14:01:13.478
        - link "etcd":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s117
        - code: go.etcd.io/etcd/server/v3/storage/mvcc.(*storeTxnWrite).put
      - listitem "ステップ 118":
        - text: "118."
        - time: 14:01:13.478
        - link "kube-apiserver":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s118
        - code: k8s.io/apiserver/pkg/storage/etcd3.parseEvent
      - listitem "ステップ 120":
        - text: "120."
        - time: 14:01:13.478
        - link "etcd":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s120
        - code: go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn
      - listitem "ステップ 121":
        - text: "121."
        - time: 14:01:13.479
        - link "kube-apiserver":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s121
        - code: go.etcd.io/etcd/client/v3/kubernetes.Client.OptimisticPut
      - listitem "ステップ 123":
        - text: "123."
        - time: 14:01:13.478
        - link "etcd":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s123
        - code: go.etcd.io/etcd/server/v3/etcdserver/api/v3rpc.(*serverWatchStream).sendLoop
      - listitem "ステップ 124":
        - text: "124."
        - time: 14:01:13.484
        - link "kube-apiserver":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s124
        - code: k8s.io/apiserver/pkg/storage/etcd3.parseEvent
      - listitem "ステップ 126":
        - text: "126."
        - time: 14:01:13.481
        - link "etcd":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s126
        - code: go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn
      - listitem "ステップ 127":
        - text: "127."
        - time: 14:01:13.483
        - link "etcd":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s127
        - code: go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn
      - listitem "ステップ 128":
        - text: "128."
        - time: 14:01:13.485
        - link "kube-apiserver":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s128
        - code: go.etcd.io/etcd/client/v3/kubernetes.Client.OptimisticPut
      - listitem "ステップ 130":
        - text: "130."
        - time: 14:01:13.483
        - link "etcd":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s130
        - code: go.etcd.io/etcd/server/v3/storage/mvcc.(*storeTxnWrite).put
      - listitem "ステップ 131":
        - text: "131."
        - time: 14:01:13.485
        - link "kube-apiserver":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s131
        - code: k8s.io/apiserver/pkg/storage/etcd3.parseEvent
      - listitem "ステップ 133":
        - text: "133."
        - time: 14:01:13.483
        - link "etcd":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s133
        - code: go.etcd.io/etcd/server/v3/etcdserver/api/v3rpc.(*serverWatchStream).sendLoop
      - listitem "ステップ 134":
        - text: "134."
        - time: 14:01:13.485
        - link "kube-apiserver":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s134
        - code: go.etcd.io/etcd/client/v3/kubernetes.Client.OptimisticPut
      - listitem "ステップ 136":
        - text: "136."
        - time: 14:01:13.483
        - link "etcd":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s136
        - code: go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn
      - listitem "ステップ 137":
        - text: "137."
        - time: 14:01:13.491
        - link "kube-apiserver":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s137
        - code: go.etcd.io/etcd/client/v3/kubernetes.Client.OptimisticPut
      - listitem "ステップ 139":
        - text: "139."
        - time: 14:01:13.484
        - link "etcd":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s139
        - code: go.etcd.io/etcd/server/v3/storage/mvcc.(*storeTxnWrite).put
      - listitem "ステップ 141":
        - text: "141."
        - time: 14:01:13.484
        - link "etcd":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s141
        - code: go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn
      - listitem "ステップ 143":
        - text: "143."
        - time: 14:01:13.484
        - link "etcd":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s143
        - code: go.etcd.io/etcd/server/v3/etcdserver/api/v3rpc.(*serverWatchStream).sendLoop
      - listitem "ステップ 147":
        - text: "147."
        - time: 14:01:13.485
        - link "kube-controller-manager":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s147
        - code: k8s.io/kubernetes/pkg/controller/util/consistency.(*RealConsistencyStore).WroteAt
      - listitem "ステップ 149":
        - text: "149."
        - time: 14:01:13.489
        - link "etcd":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s149
        - code: go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn
      - listitem "ステップ 151":
        - text: "151."
        - time: 14:01:13.491
        - link "etcd":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s151
        - code: go.etcd.io/etcd/server/v3/storage/mvcc.(*storeTxnWrite).put
      - listitem "ステップ 152":
        - text: "152."
        - time: 14:01:13.491
        - link "etcd":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s152
        - code: go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn
      - listitem "ステップ 155":
        - text: "155."
        - time: 14:01:13.485
        - link "kube-controller-manager":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s155
        - code: k8s.io/kubernetes/pkg/controller/util/consistency.(*RealConsistencyStore).WroteAt
      - listitem "ステップ 186":
        - text: "186."
        - time: 14:01:16.546
        - link "etcd":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s186
        - code: go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn
      - listitem "ステップ 187":
        - text: "187."
        - time: 14:01:16.549
        - link "etcd":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s187
        - code: go.etcd.io/etcd/server/v3/storage/mvcc.(*storeTxnWrite).put
      - listitem "ステップ 188":
        - text: "188."
        - time: 14:01:16.549
        - link "etcd":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s188
        - code: go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn
      - listitem "ステップ 189":
        - text: "189."
        - time: 14:01:16.549
        - link "etcd":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s189
        - code: go.etcd.io/etcd/server/v3/etcdserver/api/v3rpc.(*serverWatchStream).sendLoop
      - listitem "ステップ 190":
        - text: "190."
        - time: 14:01:16.549
        - link "kube-apiserver":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s190
        - code: go.etcd.io/etcd/client/v3/kubernetes.Client.OptimisticPut
      - listitem "ステップ 191":
        - text: "191."
        - time: 14:01:16.550
        - link "kube-apiserver":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s191
        - code: k8s.io/apiserver/pkg/storage/etcd3.parseEvent
      - listitem "ステップ 194":
        - text: "194."
        - time: 14:01:16.557
        - link "kube-apiserver":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s194
        - code: k8s.io/apiserver/pkg/storage/etcd3.parseEvent
      - listitem "ステップ 195":
        - text: "195."
        - time: 14:01:16.557
        - link "kube-apiserver":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s195
        - code: go.etcd.io/etcd/client/v3/kubernetes.Client.OptimisticPut
      - listitem "ステップ 197":
        - text: "197."
        - time: 14:01:16.555
        - link "etcd":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s197
        - code: go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn
      - listitem "ステップ 200":
        - text: "200."
        - time: 14:01:16.556
        - link "etcd":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s200
        - code: go.etcd.io/etcd/server/v3/storage/mvcc.(*storeTxnWrite).put
      - listitem "ステップ 203":
        - text: "203."
        - time: 14:01:16.556
        - link "etcd":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s203
        - code: go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn
      - listitem "ステップ 205":
        - text: "205."
        - time: 14:01:16.556
        - link "etcd":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s205
        - code: go.etcd.io/etcd/server/v3/etcdserver/api/v3rpc.(*serverWatchStream).sendLoop
      - listitem "ステップ 210":
        - text: "210."
        - time: 14:01:16.557
        - link "kube-controller-manager":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s210
        - code: k8s.io/kubernetes/pkg/controller/util/consistency.(*RealConsistencyStore).WroteAt
      - listitem "ステップ 220":
        - text: "220."
        - time: 14:01:16.557
        - link "kube-controller-manager":
          - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s220
        - code: k8s.io/kubernetes/pkg/controller/util/consistency.(*RealConsistencyStore).WroteAt
  - region "ステップ":
    - heading "ID s34 のステップ" [level=2]
    - link "読む画面で開く":
      - /url: /traces/20261221T050110.116Z-6f32bb20fc27/read/s34
    - paragraph:
      - text: "34."
      - time: 14:01:13.437
      - text: kube-controller-manager
      - code: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment
      - text: ・ goroutine 1620
    - paragraph: このステップのキー
    - list "このステップのキー":
      - listitem:
        - text: "workqueue のキー:"
        - code: kube-controller-manager/default/detail-sync-mxwt4mza
    - region "関連付け":
      - heading "関連付け" [level=3]
      - list:
        - listitem "前のステップ ステップ 33":
          - paragraph:
            - text: "前のステップ:"
            - link "ステップ 33":
              - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s33
            - text: kube-controller-manager k8s.io/client-go/util/workqueue.(*Typed[string]).Add（ルール workqueue-branch）
          - list "根拠":
            - listitem:
              - text: "workqueue のキー:"
              - code: kube-controller-manager/default/detail-sync-mxwt4mza
        - listitem "次のステップ ステップ 35":
          - paragraph:
            - text: "次のステップ:"
            - link "ステップ 35":
              - /url: /traces/20261221T050110.116Z-6f32bb20fc27/steps/s35
            - text: kube-controller-manager k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment（ルール kcm-sync-object）
          - list "根拠":
            - listitem:
              - text: "workqueue のキー:"
              - code: kube-controller-manager/default/detail-sync-mxwt4mza
    - region "関数の流れ":
      - heading "関数の流れ" [level=3]
      - list "呼び出し元から順の関数":
        - listitem:
          - button "標準ライブラリと vendor の関数 2 個（標準ライブラリ 2）"
        - listitem "関数 deployment.(*DeploymentController).Run.func2":
          - paragraph:
            - code: deployment.(*DeploymentController).Run.func2
            - text: pkg/controller/deployment/deployment_controller.go:195
          - button "deployment.(*DeploymentController).Run.func2 のソースコード": ソース
          - link "deployment.(*DeploymentController).Run.func2 を詳しく記録する":
            - /url: /detailed-functions?component=kube-controller-manager&function=k8s.io%2Fkubernetes%2Fpkg%2Fcontroller%2Fdeployment.%28*DeploymentController%29.Run.func2
            - text: 詳しく記録する
        - listitem "関数 wait.UntilWithContext":
          - paragraph:
            - code: wait.UntilWithContext
            - text: staging/src/k8s.io/apimachinery/pkg/util/wait/backoff.go:172
          - button "wait.UntilWithContext のソースコード": ソース
          - link "wait.UntilWithContext を詳しく記録する":
            - /url: /detailed-functions?component=kube-controller-manager&function=k8s.io%2Fapimachinery%2Fpkg%2Futil%2Fwait.UntilWithContext
            - text: 詳しく記録する
        - listitem "関数 wait.JitterUntilWithContext":
          - paragraph:
            - code: wait.JitterUntilWithContext
            - text: staging/src/k8s.io/apimachinery/pkg/util/wait/backoff.go:223
          - button "wait.JitterUntilWithContext のソースコード": ソース
          - link "wait.JitterUntilWithContext を詳しく記録する":
            - /url: /detailed-functions?component=kube-controller-manager&function=k8s.io%2Fapimachinery%2Fpkg%2Futil%2Fwait.JitterUntilWithContext
            - text: 詳しく記録する
        - listitem "関数 wait.BackoffUntilWithContext":
          - paragraph:
            - code: wait.BackoffUntilWithContext
            - text: staging/src/k8s.io/apimachinery/pkg/util/wait/backoff.go:256
          - button "wait.BackoffUntilWithContext のソースコード": ソース
          - link "wait.BackoffUntilWithContext を詳しく記録する":
            - /url: /detailed-functions?component=kube-controller-manager&function=k8s.io%2Fapimachinery%2Fpkg%2Futil%2Fwait.BackoffUntilWithContext
            - text: 詳しく記録する
        - listitem "関数 wait.BackoffUntilWithContext.func1":
          - paragraph:
            - code: wait.BackoffUntilWithContext.func1
            - text: staging/src/k8s.io/apimachinery/pkg/util/wait/backoff.go:255
          - button "wait.BackoffUntilWithContext.func1 のソースコード": ソース
          - link "wait.BackoffUntilWithContext.func1 を詳しく記録する":
            - /url: /detailed-functions?component=kube-controller-manager&function=k8s.io%2Fapimachinery%2Fpkg%2Futil%2Fwait.BackoffUntilWithContext.func1
            - text: 詳しく記録する
        - listitem "関数 deployment.(*DeploymentController).worker-fm":
          - paragraph:
            - code: deployment.(*DeploymentController).worker-fm
            - text: <autogenerated>:1
          - button "deployment.(*DeploymentController).worker-fm のソースコード": ソース
          - link "deployment.(*DeploymentController).worker-fm を詳しく記録する":
            - /url: /detailed-functions?component=kube-controller-manager&function=k8s.io%2Fkubernetes%2Fpkg%2Fcontroller%2Fdeployment.%28*DeploymentController%29.worker-fm
            - text: 詳しく記録する
        - listitem "関数 deployment.(*DeploymentController).worker":
          - paragraph:
            - code: deployment.(*DeploymentController).worker
            - text: pkg/controller/deployment/deployment_controller.go:497
          - button "deployment.(*DeploymentController).worker のソースコード": ソース
          - link "deployment.(*DeploymentController).worker を詳しく記録する":
            - /url: /detailed-functions?component=kube-controller-manager&function=k8s.io%2Fkubernetes%2Fpkg%2Fcontroller%2Fdeployment.%28*DeploymentController%29.worker
            - text: 詳しく記録する
        - listitem "関数 deployment.(*DeploymentController).processNextWorkItem":
          - paragraph:
            - code: deployment.(*DeploymentController).processNextWorkItem
            - text: pkg/controller/deployment/deployment_controller.go:508
          - button "deployment.(*DeploymentController).processNextWorkItem のソースコード": ソース
          - link "deployment.(*DeploymentController).processNextWorkItem を詳しく記録する":
            - /url: /detailed-functions?component=kube-controller-manager&function=k8s.io%2Fkubernetes%2Fpkg%2Fcontroller%2Fdeployment.%28*DeploymentController%29.processNextWorkItem
            - text: 詳しく記録する
        - listitem "関数 deployment.(*DeploymentController).syncDeployment-fm":
          - paragraph:
            - code: deployment.(*DeploymentController).syncDeployment-fm
            - text: <autogenerated>:1
          - button "deployment.(*DeploymentController).syncDeployment-fm のソースコード": ソース
          - link "deployment.(*DeploymentController).syncDeployment-fm を詳しく記録する":
            - /url: /detailed-functions?component=kube-controller-manager&function=k8s.io%2Fkubernetes%2Fpkg%2Fcontroller%2Fdeployment.%28*DeploymentController%29.syncDeployment-fm
            - text: 詳しく記録する
        - listitem "関数 deployment.(*DeploymentController).syncDeployment":
          - paragraph:
            - code: deployment.(*DeploymentController).syncDeployment
            - text: pkg/controller/deployment/deployment_controller.go:589
          - button "deployment.(*DeploymentController).syncDeployment のソースコード": ソース
          - link "deployment.(*DeploymentController).syncDeployment を詳しく記録する":
            - /url: /detailed-functions?component=kube-controller-manager&function=k8s.io%2Fkubernetes%2Fpkg%2Fcontroller%2Fdeployment.%28*DeploymentController%29.syncDeployment
            - text: 詳しく記録する
          - button "deployment.(*DeploymentController).syncDeployment の引数とローカル変数": 引数とローカル変数
```

# Test source

```ts
  91  | 
  92  | /** 開いた値のうち、引数 name の行。 */
  93  | const argItem = (scope: Page | Locator, name: string) =>
  94  |   scope.getByRole("list", { name: "引数", exact: true }).first().getByRole("listitem", { name, exact: true });
  95  | 
  96  | /** トレースのページの、ステップの並びの行（スナップショットや起動し直しのマークも含む）。 */
  97  | const stepRows = (page: Page) => page.getByRole("list", { name: "ステップ", exact: true }).getByRole("listitem");
  98  | 
  99  | /** トレースのページの、kube-scheduler の binding の POST（DefaultBinder.Bind）のステップの行。 */
  100 | const bindRows = (page: Page) => stepRows(page).filter({ hasText: "defaultbinder.DefaultBinder.Bind" });
  101 | 
  102 | /** トレースのページの、コンポーネントを起動し直したマーク。 */
  103 | const restartMarks = (page: Page) => page.getByRole("listitem", { name: /の起動し直し$/ });
  104 | 
  105 | /** トレースを開き、記録が完了した表示になるまで待つ。 */
  106 | async function openFinishedTrace(page: Page, traceId: string): Promise<void> {
  107 |   await page.goto(traceUrl(traceId));
  108 |   await expect(page.getByLabel("記録の状態")).toHaveText(/^完了/, { timeout: 5 * 60_000 });
  109 | }
  110 | 
  111 | /** ブレークポイントのページで、component の location（関数の名前）にブレークポイントを置く。 */
  112 | async function setBreakpoint(page: Page, component: string, location: string): Promise<void> {
  113 |   await page.goto("/breakpoints");
  114 |   // 置くフォームはモーダルの中にある（#526）。
  115 |   await page.getByRole("button", { name: "ブレークポイントを置く" }).click();
  116 |   const form = page.getByRole("dialog").getByRole("form", { name: "ブレークポイントを置く" });
  117 |   const select = form.getByLabel("コンポーネント");
  118 |   await expect(select.locator("option", { hasText: component })).toHaveCount(1);
  119 |   await select.selectOption(component);
  120 |   await form.getByLabel("位置").fill(location);
  121 |   await form.getByRole("button", { name: "置く" }).click();
  122 |   await expect(page.getByRole("alert", { name: "操作の失敗" })).toHaveCount(0);
  123 |   await expect(page.getByRole("list", { name: "置いたブレークポイント" })).toContainText(location);
  124 | }
  125 | 
  126 | /** ブレークポイントのページで、component の location のブレークポイントを「外す」で外す。 */
  127 | async function clearBreakpointInUi(page: Page, request: APIRequestContext, component: string, location: string) {
  128 |   for (const id of await breakpointIds(request, component, location)) {
  129 |     await page.getByRole("button", { name: `ブレークポイント ${id} を外す` }).click();
  130 |     await expect(page.getByRole("listitem", { name: `ブレークポイント ${id}` })).toHaveCount(0);
  131 |   }
  132 | }
  133 | 
  134 | /** ブレークポイントのページの、止まっているコンポーネントがないことの表示。 */
  135 | async function expectNothingStopped(page: Page): Promise<void> {
  136 |   await expect(page.getByLabel("止まっているコンポーネント")).toHaveText("止まっているコンポーネントはありません", {
  137 |     timeout: 2 * 60_000,
  138 |   });
  139 | }
  140 | 
  141 | /** スナップショットの一覧の、id の行。 */
  142 | const snapshotItem = (page: Page, id: string) =>
  143 |   page
  144 |     .getByRole("list", { name: "スナップショット", exact: true })
  145 |     .getByRole("listitem", { name: `スナップショット ${id}` });
  146 | 
  147 | /** スナップショットの一覧から component のダンプを開き、goroutine の1つのスタックと、引数・ローカル変数を開く。 */
  148 | async function openDump(page: Page, snapshotId: string, component: string): Promise<void> {
  149 |   await page.goto("/snapshots");
  150 |   await snapshotItem(page, snapshotId)
  151 |     .getByRole("link", { name: `${component} のダンプの goroutine を見る` })
  152 |     .click();
  153 |   await expect(page.getByRole("heading", { name: `スナップショット ${snapshotId} の ${component}` })).toBeVisible();
  154 |   // 初めて開くときは、コンポーネントのコンテナのエージェントがダンプを開くので時間がかかる。
  155 |   await expect(page.getByLabel("goroutine の数")).toContainText("goroutine は", { timeout: 5 * 60_000 });
  156 |   await page
  157 |     .getByRole("list", { name: "goroutine", exact: true })
  158 |     .getByRole("button", { name: /^goroutine \d+ を開く$/ })
  159 |     .first()
  160 |     .click();
  161 |   const stack = page.getByRole("list", { name: /^goroutine \d+ のスタック$/ });
  162 |   await expect(stack).toBeVisible({ timeout: 2 * 60_000 });
  163 |   await stack
  164 |     .getByRole("button", { name: /の引数とローカル変数$/ })
  165 |     .first()
  166 |     .click();
  167 |   await expect(stack.getByRole("list", { name: /^(引数|ローカル変数)$/ }).first()).toBeVisible();
  168 | }
  169 | 
  170 | /** 観測する箇所のページの、足す定義のフォームに書いて「足す」を押す。 */
  171 | async function addProbe(page: Page, id: string, fn: string, extract: readonly [string, string][]): Promise<void> {
  172 |   const form = page.getByRole("form", { name: "観測する箇所を足す" });
  173 |   await form.getByLabel("ID", { exact: true }).fill(id);
  174 |   await form.getByLabel("関数", { exact: true }).fill(fn);
  175 |   await form.getByRole("radio", { name: "関数の入口" }).check();
  176 |   await form.getByLabel("ステップの種類", { exact: true }).fill("scenario-added");
  177 |   for (const [i, [name, expr]] of extract.entries()) {
  178 |     if (i > 0) {
  179 |       await form.getByRole("button", { name: "取り出す値を増やす" }).click();
  180 |     }
  181 |     await form.getByLabel(`取り出す値 ${i + 1} の名前`).fill(name);
  182 |     await form.getByLabel(`取り出す値 ${i + 1} の式`).fill(expr);
  183 |   }
  184 |   await form.getByRole("button", { name: "足す", exact: true }).click();
  185 | }
  186 | 
  187 | test("kube-controller-manager で Deployment を処理したステップを開く", async ({ page, request }) => {
  188 |   const errors = collectErrors(page);
  189 |   const { traceId, stepId, name } = await deploymentSyncStep(request);
  190 |   await page.goto(stepUrl(traceId, stepId));
> 191 |   await expect(page.getByRole("heading", { name: `ステップ ${stepId}`, exact: true })).toBeVisible();
      |                                                                                    ^ Error: expect(locator).toBeVisible() failed
  192 |   await expect(page.getByLabel("ステップの概要")).toContainText(kcm);
  193 | 
  194 |   // スタックは呼び出し元から順に並び、最後がこのステップの関数（syncDeployment）。その前に呼び出し元の
  195 |   // DeploymentController の関数（worker、processNextWorkItem）がある。
  196 |   const names = await mainFrameNames(callerFirstList(page));
  197 |   expect(names.at(-1)).toBe(syncDeploymentShort);
  198 |   expect(names.slice(0, -1).some((n) => n.includes("(*DeploymentController)."))).toBe(true);
  199 | 
  200 |   // このステップの関数の引数とローカル変数。key は送った Deployment の workqueue のキー。
  201 |   await openFrameValues(page, syncDeploymentShort);
  202 |   await expect(argItem(page, "key")).toContainText(`default/${name}`);
  203 |   expect(errors).toEqual([]);
  204 | });
  205 | 
  206 | test("ステップの中の関数の流れを開く", async ({ page, request }) => {
  207 |   const errors = collectErrors(page);
  208 |   const { traceId, stepId } = await deploymentSyncStep(request);
  209 |   await page.goto(stepUrl(traceId, stepId));
  210 |   const flow = callerFirstList(page);
  211 |   // 主要な関数（Kubernetes のリポジトリの中の関数）は1つずつ行に出る。
  212 |   const names = await mainFrameNames(flow);
  213 |   expect(names).toContain(syncDeploymentShort);
  214 | 
  215 |   // 標準ライブラリと vendor の関数は折りたたまれ、クリックするとその中の関数が出る（goroutine の始まりの
  216 |   // runtime.goexit があるので、折りたたみは少なくとも1つある）。
  217 |   const folded = flow.getByRole("button", { name: /標準ライブラリと vendor の関数 \d+ 個/ }).first();
  218 |   await expect(folded).toHaveAttribute("aria-expanded", "false");
  219 |   await expect(flow.getByRole("list", { name: "折りたたんだ関数" })).toHaveCount(0);
  220 |   await folded.click();
  221 |   await expect(folded).toHaveAttribute("aria-expanded", "true");
  222 |   const inner = flow.getByRole("list", { name: "折りたたんだ関数" }).first();
  223 |   await expect(frameItems(inner).first()).toBeVisible();
  224 |   expect(errors).toEqual([]);
  225 | });
  226 | 
  227 | test("syncDeployment を詳しく記録する関数に指定して、Deployment を送信する", async ({ page, request }) => {
  228 |   const errors = collectErrors(page);
  229 |   const name = newName("detail-full");
  230 |   try {
  231 |     // 画面で syncDeployment を詳しく記録する関数に指定する（スナップショットを取る回数はデフォルトのまま）。
  232 |     await page.goto("/detailed-functions");
  233 |     // 指定するフォームはモーダルの中にある（#526）。
  234 |     await page.getByRole("button", { name: "関数を指定する" }).click();
  235 |     const form = page.getByRole("dialog").getByRole("form", { name: "詳しく記録する関数を指定する" });
  236 |     const select = form.getByLabel("コンポーネント");
  237 |     await expect(select.locator("option", { hasText: kcm })).toHaveCount(1);
  238 |     await select.selectOption(kcm);
  239 |     await form.getByLabel("関数", { exact: true }).fill(syncDeploymentFn);
  240 |     await form.getByRole("button", { name: "指定する" }).click();
  241 |     // 完了の文は #453 で「指定しました。スナップショットを取る回数は N です。」に変わった。前の文でも通るよう、
  242 |     // 共通の部分だけを見る。
  243 |     const done = page.getByRole("status");
  244 |     await expect(done).toContainText(`${syncDeploymentShort} を`);
  245 |     await expect(done).toContainText("指定しました。");
  246 |     const item = page.getByRole("listitem", { name: `${kcm} の ${syncDeploymentShort}` });
  247 |     await expect(item).toBeVisible();
  248 | 
  249 |     // 送信し、syncDeployment のステップを開く。いま見られるのは、観測した関数（syncDeployment）のフレームの値。
  250 |     const trace = await submitAndWait(request, name);
  251 |     const step = await firstStepOf(request, trace.id, "kcm-deployment-sync");
  252 |     await page.goto(stepUrl(trace.id, step.id));
  253 |     await openFrameValues(page, syncDeploymentShort);
  254 |     await expect(argItem(page, "key")).toContainText(`default/${name}`);
  255 | 
  256 |     // 元に戻す（画面の「外す」で外す）。
  257 |     await page.goto("/detailed-functions");
  258 |     await item.getByRole("button", { name: `${syncDeploymentShort} を外す` }).click();
  259 |     await expect(page.getByRole("status")).toHaveText(`${syncDeploymentShort} を外しました。`);
  260 |     await expect(item).toHaveCount(0);
  261 |   } finally {
  262 |     await tryCall(request, "DetailedFunctionService", "RemoveDetailedFunction", {
  263 |       component: kcm,
  264 |       function: syncDeploymentFn,
  265 |     });
  266 |   }
  267 |   expect(errors).toEqual([]);
  268 | 
  269 |   // まだ main にない部分（#372。fork で取るスナップショット）。指定は画面と API で持てるが、
  270 |   // 記録はまだ指定を使わず、観測した関数のフレームの値しか記録しない（eBPF の方式は呼び出し元のフレームの値を読まない）。
  271 |   // 手で確かめる手順（#372 が入ってから）:
  272 |   //   1. 詳しく記録する関数のページで、kube-controller-manager の syncDeployment を指定する。
  273 |   //   2. Deployment を送り、トレースの syncDeployment のステップを開く。
  274 |   //   3. 関数の流れの「すべてのフレーム」（呼び出し元の worker、processNextWorkItem なども）に「引数とローカル変数」が
  275 |   //      出ること。interface の値（ctx など）に具象型が「型 (具象型)」の形で出ること。ポインタ（dc など）を開くと、
  276 |   //      指す先の構造体のフィールドまで開け、syncDeployment の中で読んだ Deployment が *apps.Deployment として見えること。
  277 |   //   4. 外すと、次の送信からは観測した関数のフレームの値だけに戻ること。
  278 |   test.fixme(true, "#372: 詳しく記録する関数の全フレームの値（fork で取るスナップショット）はまだ画面で見られない");
  279 | });
  280 | 
  281 | test("ブラウザから syncDeployment にブレークポイントを設定して、Deployment を送信する", async ({ page, request }) => {
  282 |   test.setTimeout(30 * 60_000);
  283 |   const errors = collectErrors(page);
  284 |   const name = newName("detail-bp-sync");
  285 |   try {
  286 |     await waitNoRecording(request);
  287 |     await setBreakpoint(page, kcm, syncDeploymentFn);
  288 |     await submit(request, "create", deployment(name, 1));
  289 |     // ほかの Deployment の sync で止まったら続きを実行し、送ったものの sync で止まるのを待つ。
  290 |     await waitStopMatching(request, kcm, (stack) => topArgText(stack, "key").includes(`default/${name}`));
  291 | 
```