# 0031 kube-apiserver が要求を受け取ってから etcd に書くまでを観測する

- 関係する Issue: #1090
- 状態: 試した（7つの関数の入口を、組み込みの観測する箇所に足した。[0016](../decisions/0016-trace-filtering.md) の 2027-01-02 の追記）
- 試した環境: x86_64、Linux、4 CPU。Kubernetes v1.38.0（Go 1.27.5）、v1.36.0（Go 1.26.2）、v1.30.0（Go 1.22.2）、v1.28.0（Go 1.20.7）、v1.17.0（Go 1.13.15）と etcd v3.6.8 を `-N -l` でビルドし、127.0.0.1 で動かした。Node は模擬。Mac の OrbStack の中では試していない。
- 道具: [experiments/request-path](../../experiments/request-path/README.md)

## 確かめたこと

Deployment を送信したときのトレースは、kube-apiserver が etcd に書くところ（`OptimisticPut`）から始まっていた。その前の、要求を受け取り、デコードし、admission と検証を通るまでを、送信したデータの処理として順に読めるようにするには、どの関数を観測すればよいか。

## 処理の流れ（v1.36.0）

1つの要求を、2つの goroutine が続けて処理する。

1. 要求を受け取った goroutine が本文を読み（`handlers.limitedReadBody`）、デコードする（`versioning.(*codec).Decode`）。
2. そこから始めた goroutine（[`finisher.FinishRequest`](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/endpoints/handlers/finisher/finisher.go?plain=1)）が、オブジェクトを書き換える admission（`chainAdmissionHandler.Admit`）、検証（`rest.BeforeCreate` か `rest.BeforeUpdate`）、確かめるだけの admission（`chainAdmissionHandler.Validate`）を順に呼び、etcd に書く。

PATCH（`kubectl apply` の更新と Server-Side Apply を含む）は、デコードと適用を2つめの goroutine の中で行う（`(*patcher).applyPatch`）。

## 選んだ関数

| 観測する箇所 | 関数 | 置けるバージョン |
| --- | --- | --- |
| `apiserver-request-body` | `handlers.limitedReadBody`（v1.13 以前は `readBody`） | v1.6 から |
| `apiserver-decode` | `versioning.(*codec).Decode`（引数 `defaultGVK` が nil でないときだけ） | v1.6 から |
| `apiserver-patch-apply` | `handlers.(*patcher).applyPatch` | v1.11 から |
| `apiserver-admit` | `admission.chainAdmissionHandler.Admit` | v1.6 から |
| `apiserver-validate-create`、`apiserver-validate-update` | `rest.BeforeCreate`、`rest.BeforeUpdate` | v1.6 から |
| `apiserver-admission-validate` | `admission.chainAdmissionHandler.Validate` | v1.9 から |

v1.6.0 から v1.38.0 までの33のマイナーバージョンのソースで、表のとおりに置けることを確かめた（`sourcecheck_test.go`）。

`createHandler` の中でデコードを呼ぶ行は `createHandler` が返す関数リテラルの中にある。行の定義は関数リテラルの中を指せないので、呼ばれる側の `Decode` の入口に置いた。`Decode` は etcd から読んだものにも使われるが、そのときは `defaultGVK` が nil なので、条件で分けられる（[create.go](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/endpoints/handlers/create.go?plain=1#L127)、[etcd3/decoder.go](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/storage/etcd3/decoder.go?plain=1#L66)）。

## 関連付け

2つの goroutine は、後の goroutine が持つ、自分を始めた goroutine の ID（`runtime.curg.parentGoid`）で結べた。同じ goroutine の中は goroutine の ID で結ぶ。書き込みの要求では、どちらの goroutine も要求ごとに新しい（前の goroutine は、時間切れを見張る [WithTimeout](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/server/filters/timeout.go?plain=1#L101) が始める）。断られると同じ goroutine で admission や patch の適用からやり直すので、時刻が前で最も近いものに結ぶ。

v1.36.0 で次の操作を1つずつ行い、どれも受け取りから etcd への書き込み（削除は etcd からの削除）までがつながり、関係する処理として残った。作成、`kubectl apply` の更新、Server-Side Apply の作成と更新、PUT、scale、merge patch、削除。etcd に断られてやり直した書き込みも、同じ受け取りにつながった。

kubectl で Deployment（replicas: 3）を作ったトレースの最初は、次の順になった（v1.38.0）。

| 順 | コンポーネント | 関数 | 取り出した値 |
| --- | --- | --- | --- |
| 1 | kube-apiserver | `limitedReadBody` | POST /apis/apps/v1/namespaces/default/deployments |
| 2 | kube-apiserver | `Decode` | apps/v1 Deployment |
| 3 | kube-apiserver | `Admit` | CREATE deployments default/web |
| 4 | kube-apiserver | `BeforeCreate` | |
| 5 | kube-apiserver | `Validate` | CREATE deployments default/web |
| 6 | kube-apiserver | `OptimisticPut` | /registry/deployments/default/web |
| 7 | etcd | `Txn` | /registry/deployments/default/web |

replicas を -1 にした Deployment は検証で断られ、関係する処理は 1 から 4 までの4件だけになった。

## 古いバージョン

- v1.30.0: 受け取りから `Validate` までがつながった。v1.31 以前の etcd への書き込みは別の関数なので（`probes.yaml` の先頭の説明）、書き込みのステップは前と同じく出ない。
- v1.28.0: `Admit` から先はつながったが、受け取りとデコードは「送信したデータに関係しない処理」に入った。v1.28.0 は Go 1.20 でビルドするので、`runtime.g` に `parentGoid` がない（Go 1.21 から）。この値を読めないことは、トレースのページに出る。
- v1.17.0: 作成と更新で通る6つの関数（patch の適用を除く）を、値と一緒に観測できた。関連付けはできず、`Admit` と `Validate` は「関連付けられなかった処理」に、受け取りとデコードは「送信したデータに関係しない処理」に入った。x86_64 では、Go 1.16 以前でビルドしたプログラムの goroutine の ID を読めないため（[0029](0029-old-kubernetes-versions.md) の 3）。Mac（arm64）では読める見込みだが、確かめていない。v1.17 以前の作成では、`Admit` を1つめの goroutine で呼ぶ（[create.go](https://github.com/kubernetes/kubernetes/blob/v1.17.0/staging/src/k8s.io/apiserver/pkg/endpoints/handlers/create.go?plain=1#L142)）ので、goroutine の ID を読めるときは、受け取り、デコード、`Admit` がつながるように、関連付けのルールを書いた。

## ステップの数と負荷

replicas: 3 の Deployment を1つ作り、約11秒記録した（v1.38.0、それぞれ1回）。

| 分け方 | 足す前 | 足した後 |
| --- | --- | --- |
| すべてのステップ | 300 | 450 |
| 関係する処理 | 158 | 194 |
| 関連付けられなかった処理 | 58 | 67 |
| 送信したデータに関係しない処理 | 84 | 189 |

増えた「関係しない処理」は、リースの更新など、ほかの要求のもの。

- 取りこぼしはどの記録でも 0 件だった。20個の Deployment を続けて作った記録（7104 ステップ）と、3000個の ConfigMap の一覧を6つ同時に読ませた記録（v1.30.0。etcd から読んだものをデコードするたびに、条件で捨てるイベントが届く）も含む。
- 200個の ConfigMap を作る時間は、記録なしで 871 ms と 945 ms、足す前の記録で 1061 ms と 925 ms、足した後の記録で 1034 ms と 914 ms（v1.38.0、2回ずつ）。足す前と後の差は、回ごとのばらつきより小さい。
- 3000個の一覧を6つ同時に読む時間は、記録なしで 322 ms と 316 ms、足す前の記録で 292 ms（1回）、足した後の記録で 400 ms と 361 ms（v1.30.0）。デコードが集中すると、遅くなる。

## 「同じ形のトレース」への影響

20個の Deployment を続けて作ると、14個では Deployment controller の status の更新が kube-apiserver に1回断られ、6個では2回断られた。更新の `resourceVersion` が古いときに、kube-apiserver が `Admit` のあと検証に進まずに 409 を返すもので、回数はタイミングで変わる。数のまま比べると同じ形にならないので、要件に「kube-apiserver が検証の前に断った更新は比べない」を足し、画面の比較もそのとおりにした。

v1.31 以前では、etcd に断られた書き込みのステップも見えないので、kube-apiserver が同じ goroutine で前の処理からやり直したことから、断られた回を見分けて除く。

直したあと、名前だけを変えた Deployment を1つずつ6回記録し（v1.38.0）、画面の比較の処理（`compareTraces`）に渡すと、1回目とほかの5回はどれも同じ形になった。

## サブゴールの下書きへの影響

関連付けを足しただけでは、同じトレースの下書きが16個から6個に減った。同じころに受け取った別々の要求が、同じ処理から分かれたものとしてまとめられたため。要求の受け取りから書き込みまでの関連付けを、下書きのまとめ方の判断に使わないようにし、足す前と同じ区切りになることを3つのトレースで確かめた。

## 確かめていないこと

- Mac（arm64）で、同じ関数を観測できるか。
- まとめて消す DELETE（コレクションの削除）は、2つめの goroutine からさらに別の goroutine を始めて1つずつ消すので、受け取りが削除につながらない（[store.go の DeleteCollection](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/registry/generic/registry/store.go?plain=1#L1271-L1289)）。
- 本文のない DELETE（curl など）はデコードしないので、受け取りが削除につながらない。kubectl と client-go は本文に DeleteOptions を入れて送る。
