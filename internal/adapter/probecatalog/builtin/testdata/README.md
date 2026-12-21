# 行の定義を探すテストのソース

`builtin_test.go` が、行の定義（`probes.yaml` の anchor）から探した行を確かめるのに読むファイルです。上流のリポジトリの
タグのファイルから、観測する関数の宣言と、ライセンスの見出しと package の行だけを残し、ほかの行を空にしました。行番号を
上流のファイルと同じにするためです。拡張子に `.txt` を足して、gofmt と go vet の対象から外しています。

| ディレクトリ | 上流 | タグ | 残した関数 |
| --- | --- | --- | --- |
| `kubernetes-v1.36.0` | https://github.com/kubernetes/kubernetes | v1.36.0 | 行の定義の13か所がある10の関数 |
| `etcd-v3.6.8` | https://github.com/etcd-io/etcd | v3.6.8 | `(*EtcdServer).Txn`、`(*serverWatchStream).sendLoop` |

どちらも Apache License 2.0 です（各ファイルの見出し）。ほかのバージョンで行が見つかるかは、ソースのすべてを使う
`sourcecheck_test.go`（build tag sourcecheck）で確かめます。
