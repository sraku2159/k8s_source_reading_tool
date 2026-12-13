# ブラウザのテスト（Playwright）

データの送信のページの YAML のエディタ（Monaco Editor と monaco-yaml）が、実際のブラウザで動くことを確かめる（#288）。
Chromium と WebKit の両方で回す。ブラウザを入れる必要があるので、通常の CI（`mise run test`）では回さない。

- `app/`: テスト用の入口。本物のページを、ブラウザの中で応答する偽のバックエンド（`app/fakeBackend.ts`）につないで出す。
- `tests/`: テスト（`*.e2e.ts`。vitest は拾わない）。

## 回し方

`ui/` で回す。ブラウザは初めの1回だけ入れる。

```sh
npm ci
npx playwright install chromium webkit
npm run test:e2e
```

`npm run test:e2e` は、テスト用のビルド（`vite.e2e.config.ts`、出力は `e2e/dist`）を作り、`vite preview` で出して回す。
失敗したときの記録は `npx playwright show-report e2e/report` で見られる。
