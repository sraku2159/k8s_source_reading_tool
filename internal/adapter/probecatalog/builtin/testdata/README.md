# 定義を参照先のソースで確かめるテストのソース

`builtin_test.go` が、組み込みの定義（`probes.yaml`）を参照先のソースで確かめるのに読むファイルです。上流のリポジトリの
タグのファイルから、定義の関数と型の宣言と、ライセンスの見出しと package の行だけを残し、ほかの行を空にしました。行番号を
上流のファイルと同じにするためです。定義の関数も型もないファイルは入れていません。拡張子に `.txt` を足して、gofmt と
go vet の対象から外しています。

| ディレクトリ | 上流 | タグ |
| --- | --- | --- |
| `kubernetes-v1.15.0` | https://github.com/kubernetes/kubernetes | v1.15.0（関数の名前や引数が違うバージョン） |
| `kubernetes-v1.25.0` | https://github.com/kubernetes/kubernetes | v1.25.0（関数の名前や引数が違うバージョン） |
| `kubernetes-v1.35.0` | https://github.com/kubernetes/kubernetes | v1.35.0（定義の関数の一部がないバージョン） |
| `kubernetes-v1.36.0` | https://github.com/kubernetes/kubernetes | v1.36.0 |
| `kubernetes-v1.38.0` | https://github.com/kubernetes/kubernetes | v1.38.0（関数の名前や場所、型の項目が違うバージョン） |
| `etcd-v3.3.10` | https://github.com/etcd-io/etcd | v3.3.10（go.mod がなく、パッケージのパスが github.com/coreos/etcd） |
| `etcd-v3.4.13` | https://github.com/etcd-io/etcd | v3.4.13（直下が1つのモジュール。`go.mod.txt` は module の行だけ） |
| `etcd-v3.5.4` | https://github.com/etcd-io/etcd | v3.5.4（mvcc の場所が違う） |
| `etcd-v3.6.8` | https://github.com/etcd-io/etcd | v3.6.8 |

どれも Apache License 2.0 です（各ファイルの見出し）。ソースのすべてで確かめるのは `sourcecheck_test.go`（build tag
sourcecheck）です。
