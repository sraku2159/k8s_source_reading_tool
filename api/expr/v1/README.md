# 観測の式の文法と検査のデータ

観測する箇所（`domain.Probe`）の条件（`Condition`）と取り出す値（`Extract`）の式について、どの言語の実装でも同じ結果になるように、言語によらない形で約束を書く（[0012 の移す順番の5](../../../docs/decisions/0012-portable-formats.md#移す順番案1-のとき)）。

- `grammar.ebnf`: 式の文法。[0008 の「文法」](../../../docs/decisions/0008-probe-expressions.md#文法)の正で、字句（名前、整数、文字列、空白）まで書く。
- `cases.json`: 検査のデータ。式ごとに、どちらの規則で読むかと、文法に収まるかを書く。

Go の実装（`internal/core/domain/expr.go`）は、`internal/core/domain/expr_test.go` でこのデータをすべて通す。ほかの言語で式の検査を書くときも、このデータを読んで同じ結果になることを確かめる。

## 検査のデータの形

```json
{
  "cases": [
    { "rule": "extraction", "input": "pod.ObjectMeta.UID", "valid": true },
    { "rule": "condition", "input": "x == y == z", "valid": false, "note": "比べる記号はつなげない" }
  ]
}
```

| 項目 | 意味 |
| --- | --- |
| `rule` | 読む規則。`condition` は `grammar.ebnf` の `Condition`、`extraction` は `Extraction` |
| `input` | 式の文字列 |
| `valid` | 文法に収まるなら `true`、収まらないなら `false` |
| `note` | 何を確かめる例かの説明（省いてよい） |

収まらない式のエラーの文は、実装ごとに違ってよい。Go の実装は `domain.ErrInvalidArgument` を包んだエラーを返す。

## 文法の外で確かめること

- 1つの観測する箇所に書ける取り出す式は16個まで（`domain.MaxExtractions`、[0008 の「上限」](../../../docs/decisions/0008-probe-expressions.md#上限)）。
- 名前がその位置で見えるか、型に合うか（`+` と `-` は整数どうし、比べるのは同じ種類の値どうし、`len()` はスライスと文字列、`string()` は `[]byte`）は、追跡の実装が対象のバイナリの情報で確かめる。
- 演算子の結び付きの強さ（評価のときに要る）は `grammar.ebnf` の規則の入れ子で表す。弱い順に `||`、`&&`、比べる記号、`+` と `-`。
