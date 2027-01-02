# ブラウザのテスト（Playwright）

UI で足した機能を、実際のブラウザで通しで確かめる。データの送信のページの YAML のエディタ（Monaco Editor と
monaco-yaml、#288）のほか、全体図とコンポーネントのページ、観測する箇所（#399）、詳しく記録する関数（#373）、
ブレークポイント、スナップショット、追跡のオーバーヘッド（#396）、読む画面（今の行を真ん中に出す、変数、定義のタブ、メニューの開閉、長い行の折り返し、画面の色）、ソースコードの大きさを変える操作のシナリオがある。クラスタは立てず、ブラウザの中で応答するフェイクのバックエンドにつなぐ。
Chromium と WebKit の両方で回す。ブラウザを入れる必要があるので、通常の CI（`mise run test`）では回さない。

- `app/`: テスト用の入口。本物のページを、ブラウザの中で応答するフェイクのバックエンド（`app/fakeServices.ts`）につないで出す。
  フェイクのバックエンドは、足した・外したものをページを開いているあいだ覚える。始めるページは `?route=/breakpoints` のように選ぶ。
  ルートは URL のハッシュ（`index.html#/snapshots?frame=1`）に持つので、ページを移ったことは `toHaveURL` で確かめられる。
- `tests/`: テスト（`*.e2e.ts`。vitest は拾わない）。共通の手順は `tests/support.ts`。

## 回し方

`ui/` で回す。ブラウザは初めの1回だけ入れる。

```sh
npm ci
npx playwright install chromium webkit
npm run test:e2e
```

`npm run test:e2e` は、テスト用のビルド（`vite.e2e.config.ts`、出力は `e2e/dist`）を作り、`vite preview` で出して回す。
失敗したときの記録は `npx playwright show-report e2e/report` で見られる。
