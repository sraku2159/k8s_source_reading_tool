# 共通の答え合わせのデータ（conformance）

ほかの言語で同じ処理を実装したときに、同じファイルで答え合わせをするためのデータ（判断の記録 0012 の移す順番の5、#349）。ファイルの形は、同じディレクトリの .proto のメッセージを protobuf の JSON の形（protojson、項目の名前は lowerCamel）で書いたもの。

| ファイル | 中身 | Go で読むテスト |
|---|---|---|
| `correlation.proto`、`correlation/*.json` | 関連付けのルールの場面。観測した順のイベントと、組み込みの関連付けのルール（`internal/adapter/correlationrule/builtin/rules.yaml`）が出すべき関連付けとまとまり。答え合わせの手順は `correlation.proto` の冒頭 | `internal/adapter/correlationrule/builtin/scenario_test.go` |

式の文法の検査のデータは `api/expr/v1` にある。

## 場面を足す、直すとき

- 1つの場面を1つのファイルにし、`name` をファイルの名前（拡張子を除く）と同じにする。
- 作ったデータの決まり（`docs/experiments/README.md`）に従い、実機で起きる揺れ（処理の入り混じり、関係のないイベント、やり直し）を入れる。`truth` はルールの入力ではなく、データを作る側の正解のラベル。
- `wantLinks` と `wantMerges` は、組み込みのルールの結果の全体を書く（一部ではない）。ルールの定義を変えて結果が変わるときは、変わった関連付けが正しいことを `truth` と `note` で確かめてから直す。
- 規則の要の部分に変異を入れたら場面のテストが落ちることは、`internal/adapter/correlationrule/builtin/mutate.sh` で確かめる。
