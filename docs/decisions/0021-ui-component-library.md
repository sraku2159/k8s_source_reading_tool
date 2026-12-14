# 0021 UI の部品ライブラリ

- 状態: 決定（2026-12-14）
- 関係する Issue: #502
- 関係する記録: [0001](0001-tech-stack.md)（技術の選定。UI は React と TypeScript、全体図は React Flow、コードは Monaco Editor）

## 決めること

UI には CSS がほとんどなく、ブラウザの標準の見た目のまま動いていた。上のナビはリンクが区切りなしにつながり、ヘッダーやサイドバーのようなレイアウトもない。ステップのページでは関数名、パス、ボタンが1行に詰まり、どこを見ればよいかが分からない。

見た目をそろえるために、どの部品ライブラリを使うかを決める。本人は 2026-12-14 に「部品ライブラリを入れて全画面を作り直す」案を選んだ。この記録ではそのライブラリを選ぶ。

## 前提と制約

- 要件の[実装方針](../requirements.md#実装方針)。UI はブラウザで動くものを自作し、ページを積極的に分ける。
- 0001 で選んだ React 19、React Flow（`@xyflow/react`）、Monaco Editor と一緒に使える。どちらも自分の CSS を持つので、ライブラリの CSS が上書きしない仕組みが要る。
- 画面はデータが多い。表、タブ、ツリー、コードの表示、バッジ、ツールチップ、通知、折りたたみのような、情報の多い開発ツール向けの部品がそろっている。
- ダークモードを持てる。Monaco と React Flow もダークのテーマを持つので、ライブラリの色の切り替えに合わせられる。
- vitest の jsdom と Playwright の e2e で、今と同じように役割とラベルでロケータを書ける（アクセシビリティの属性を素直に出す）。
- 画面は localhost から読むので、Monaco（数 MB）に比べて小さければ大きさは問題にならない。

## 案

大きさは今の main（6c92620）を `vite build` したときの最初に読み込む JS と CSS の大きさに対する増え方で比べた。どちらの案もヘッダー、表、タブ、バッジ、コード、ボタン、ツールチップ、選択、入力、通知、読み込み中の表示に当たる部品を最初に読み込むファイルから import して測った。Radix Themes の JS が増えていないのは、部品を import しただけで描画していないため、使わない部分が削られたからと見られる。Mantine で実際に全ページ共通の部分（外枠、ヘッダー、ナビ、パンくず）を作ったあとの大きさも参考に載せた。

|                                                | 最初に読み込む JS（gzip） | 最初に読み込む CSS（gzip）      |
| ---------------------------------------------- | ------------------------- | ------------------------------- |
| 今                                             | 956 kB（302 kB）          | 16 kB（2.7 kB）                 |
| Mantine 9.9.1                                  | 981 kB（310 kB）          | 284 kB（41.6 kB、全部品の CSS） |
| Radix Themes 3.3.0                             | 956 kB（302 kB）          | 700 kB（84.7 kB、全部品の CSS） |
| Mantine 9.9.1 で共通の部分を作ったあと（参考） | 1,046 kB（328 kB）        | 284 kB（41.8 kB）               |

### 案A: Mantine

- 内容: `@mantine/core` と `@mantine/hooks` を入れる。v7 から CSS-in-JS をやめ、ふつうの CSS ファイルで色や余白を当てる。CSS を `@layer mantine` に入れたファイル（`styles.layer.css`）があり、これを読めばレイヤーのない React Flow と Monaco の CSS が優先される。
- 要件を満たすか:
  - 部品: AppShell（ヘッダー、サイドバー、本文の枠）、NavLink、Breadcrumbs、Table、Tabs、Tree、Code、JsonInput、Badge、Tooltip、Alert、Notification、ScrollArea、Splitter などがそろい、開発ツールの密な画面に向く。
  - ダークモード: `MantineProvider` が色の切り替えを持ち、OS の設定に合わせることもできる。今の色を `useComputedColorScheme` で読めるので、React Flow（使っている 13.1 には `colorMode` がないので、class の `light` と `dark`）と Monaco の `setTheme` を同じ値で切り替えられる。
  - React 19.2 以上を前提にしており（peerDependencies）、今の React 19.3.1 で動く。
  - 依存: clsx、@floating-ui/react、react-remove-scroll、react-number-format、type-fest。CSS-in-JS の実行時のライブラリは入らない。
- 実装と保守の手間:
  - 部品は `MantineProvider` の中でしか動かないので、`main.tsx`、e2e の入口、テストの `renderAt` をこれで包む。jsdom には `window.matchMedia` がないので、テストの準備のファイルで足す。
  - 渡した `aria-label` や `role` はそのまま要素に出るので、今の役割とラベルのロケータの多くはそのまま使える。

### 案B: Radix Themes

- 内容: `@radix-ui/themes` を入れる。CSS ファイルで色を当て、アクセシビリティは Radix Primitives が受け持つ。
- 要件を満たすか:
  - 部品: Table、Tabs、Badge、Code、Callout、DataList はあるが、AppShell や NavLink にあたるレイアウトの部品と、Tree、通知がない。ヘッダーとサイドバーの枠や、値のツリーは自分で作る。
  - ダークモード: `Theme` の `appearance` で切り替えられる。
  - CSS は全部品で 85 kB（gzip）と、Mantine の倍ある。
- 実装と保守の手間: 足りない部品を自分で作るぶん、手間と見た目の判断が増える。

### 案C: MUI、Chakra UI、Ant Design

- 内容: どれも部品は多い。
- 要件を満たすか: MUI（`@mui/material` 9.6）と Chakra UI（3.38）は Emotion、Ant Design（6.7）は自前の CSS-in-JS を使い、実行時にスタイルを作って差し込む。React Flow と Monaco の CSS との順番を考える手間が増え、実行時の処理も足される。MUI の Pigment CSS は Vite のプラグインが別に要る。
- 実装と保守の手間: 大きさと実行時の負荷は測っていない。CSS-in-JS の時点で A と B より手間が多いので、測る前に外した。

## 決めたこと

案A（Mantine）にする。開発ツール向けの密な画面に要る部品が一番そろっていて、CSS をレイヤーに入れれば React Flow と Monaco の見た目を崩さない。CSS-in-JS の実行時の処理がない。共通の部分を作った時点で、最初に読み込む JS は gzip で 26 kB、CSS は 39 kB 増えたが、Monaco のチャンク（gzip で約 1 MB）に比べて小さい。CSS は、使う部品のファイルだけを読む形にすれば減らせる。

進め方:

1. 共通の部分: `MantineProvider` とテーマ、AppShell のヘッダーとサイドバー、ナビ、パンくずを作り、テストと e2e の入口を包む。色はまず明るい色だけにする。
2. 画面ごとに作り直す: 全体図、コンポーネントのページ、ソースコード、データの送信、トレース（一覧、トレース、ステップ、比較）、スナップショットとブレークポイントと詳しく記録する関数。直書きの色は Mantine の CSS 変数に置き換える。
3. ダークモード: 全部の画面が CSS 変数に移ったあとで、切り替えのボタンを足し、Monaco と React Flow のテーマを合わせる。デフォルトは OS の設定に合わせ、ヘッダーで「OS に合わせる・明るい・暗い」から選べるようにした（#509）。選んだものはブラウザの localStorage に残る。

未確認の点: Mac の実際のブラウザで、Mantine の全体のリセット（`box-sizing` など）が Monaco と React Flow の見た目に影響しないかは、共通の部分の PR のあとに確かめる。
