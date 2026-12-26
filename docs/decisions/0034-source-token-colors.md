# 0034 ソースの語の色分け

- 状態: 決定（2026-12-21 に本人が案1に決めた）
- 関係する Issue: #768

## 決めること

Go のソースの変数、関数、型などを、種類ごとに色を変えて出す方法。本人は「変数とかに色付けもしてほしい」と言った（2026-12-21）。

## 前提と制約

- 要件の「[ソースコードの閲覧と周辺情報](../requirements.md#ソースコードの閲覧と周辺情報)」に関係する。
- 今、Go のソースを出すところは2つある。
  - 読む画面のエディタ（`ui/src/pages/read/MonacoSourceView.tsx`）。Monaco の Go の色付け（Monarch）で、キーワード、文字列、数値、コメントだけに色が付く。識別子はどれも同じ色になる。
  - ステップのページのフレーム、`/components/:component/code`、モーダルのソース（`ui/src/pages/source/SourcePane.tsx`）。色はない。
- 定義へのジャンプ、実装、呼び出し元は gopls が返している（[実験の記録 0006](../experiments/0006-code-navigation.md)、`internal/adapter/codenavigator/gopls`）。
- gopls v0.24.0 は、設定の `semanticTokens` を true にすると `textDocument/semanticTokens` に答える（設定は experimental）。返す種類は namespace、type、typeParameter、parameter、variable（修飾子 readonly は定数、static はパッケージの変数）、property（フィールド）、function、method、label、keyword、string、number、comment、operator。
- Monaco には semantic tokens を受け取る操作（`registerDocumentSemanticTokensProvider`）があり、テーマの rules で種類ごとに色を決められる。

## 案

### 案1: gopls の semantic tokens

- バックエンドが gopls に `textDocument/semanticTokens/full` を問い合わせ、語の種類を画面に返す。
- 引数、ローカル変数、パッケージの変数、定数、フィールド、関数、メソッド、型、パッケージの名前を正しく分けられる。定義へのジャンプと同じ gopls の応答なので、色と定義の先が食い違わない。
- 書き換えのバージョンも、`port.BufferOverrider` で渡した中身のまま問い合わせられる。
- gopls は最初の読み込みに数分かかる。そのあいだは今の色のまま出す。
- 中心のパッケージの interface と ui.proto が変わる。

### 案2: Go の構文で1ファイルを解析する

- バックエンドが標準ライブラリの `go/parser` でファイル1つを解析し、スコープから引数、ローカル変数、import したパッケージ、そのファイルで宣言した名前を分ける。
- gopls を待たずに出せる。一方で、`x.y` の `y` がフィールドかメソッドか、ほかのファイルで宣言した名前が関数か型かは、書き方からの推測になる。
- ui.proto は変わる。

### 案3: 画面だけで推測する

- Monaco の Go の色付けに、`(` の前は関数、`.` のあとはフィールドのような決まりを足す。
- PR は1本で済む。ローカル変数、引数、フィールドを区別できず、間違った色が出る。

## 決めたこと

案1にする。ソースを読むための道具なので、間違った色は読み違いにつながる。gopls はすでに動いていて、色と定義の先が同じ答えになる。

1. 語の種類（`domain.SourceTokenKind`）は、画面で色を変えたい単位にする。gopls の variable は、修飾子でローカル変数、パッケージの変数、定数に分ける。operator は返さない（記号には色を付けない）。
2. interface は `port.TokenClassifier`（ファイル全体の語を返す）。CodeNavigator の実装が任意で満たす。`port.BufferOverrider` と同じ形にし、gopls の実装は同じプロセスで答える。
3. 語の範囲は1行の中に収める。gopls には複数行の語に対応しないと伝え、コメントや文字列を行ごとに分けて返させる。
4. 画面は、gopls が答えるまで今の色で出し、答えが来たら語の色を重ねる。色は `ui/src/ui/tokens.ts` の色の役割に足し、明るいテーマと暗いテーマの両方で読めるようにする（[0028](0028-ui-design-rules.md) の1）。
5. 実装は3つの PR に分ける。interface（domain、port、契約テスト、フェイク実装）、gopls の実装とユースケース、ui.proto と画面。interface と ui.proto の PR は、マージする前に本人が確かめる。
