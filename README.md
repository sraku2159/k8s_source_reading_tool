# kaidoku-dev

K8s解読室の執筆者が Kubernetes のソースコードを読むための道具です。ブラウザからクラスタを起動してデータを送り、そのデータがコンポーネントをまたいでどう処理されたかを追いながら、同じ画面でソースコードを読みます。

- 要件と受入条件: [docs/requirements.md](docs/requirements.md)
- 作業の回し方: [docs/development/workflow.md](docs/development/workflow.md)
- レビューの流れ: [docs/development/review.md](docs/development/review.md)

## 使い方（フェーズ1）

Mac（OrbStack）で、リポジトリの直下から次を打ちます。箱がそろうと UI の URL が出ます。

```sh
go build -o ~/kaidoku-up/kaidoku-dev ./cmd/kaidoku-dev
~/kaidoku-up/kaidoku-dev up     # 箱を用意する（初回はイメージのビルドが入る）
~/kaidoku-up/kaidoku-dev down   # 箱を消す（置き場と Kubernetes の認証局は残して次の up で使い回す。-data で置き場も消す）
~/kaidoku-up/kaidoku-dev layout # up が作る箱の並べ方（構成の定義）を JSON で書き出す。何も作らない
```

初めて試すときの手順と確かめ方: [experiments/mac-up/README.md](experiments/mac-up/README.md)
