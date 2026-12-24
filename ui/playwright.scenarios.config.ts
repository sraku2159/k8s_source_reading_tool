// 追加した機能を、本物の kaidoku-dev を相手に受入条件の行ごとに試すシナリオ（scenarios/）の設定。
// e2e/（偽のバックエンドで回すテスト）とは別にし、kaidoku-dev up でコンテナを用意した Mac で回す。回し方は scenarios/README.md。
import { defineConfig, devices } from "@playwright/test";
import { baseURL, eraseData } from "./scenarios/support/env";

export default defineConfig({
  testDir: "scenarios",
  testMatch: "**/*.scenario.ts",
  // erase/ は etcd のデータを消すので、KAIDOKU_ERASE_DATA=1 を指定したときは erase/ だけを、しないときはほかだけを動かす。
  testIgnore: eraseData ? "scenarios/*.scenario.ts" : "scenarios/erase/**",
  forbidOnly: true,
  outputDir: "scenarios/results",
  reporter: [
    ["list"],
    ["html", { open: "never", outputFolder: "scenarios/report" }],
    ["json", { outputFile: "scenarios/report/results.json" }],
  ],
  // クラスタは1つで、シナリオはその状態を変える（ビルドし直す、停止する、送信する）ので、1つずつ順に回す。
  workers: 1,
  fullyParallel: false,
  // ビルドし直しを待つシナリオがあるので、1つのシナリオの時間は長めにする。
  timeout: 40 * 60_000,
  expect: { timeout: 30_000 },
  globalSetup: "./scenarios/support/globalSetup.ts",
  use: {
    baseURL,
    trace: "retain-on-failure",
    screenshot: "only-on-failure",
    video: "retain-on-failure",
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});
