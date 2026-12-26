// 追加した機能を、本物の kaidoku-dev を相手に受入条件の行ごとに試すシナリオ（scenarios/）の設定。
// e2e/（フェイクのバックエンドで回すテスト）とは別にし、kaidoku-dev up でコンテナを用意した Mac で回す。回し方は scenarios/README.md。
import { defineConfig, devices } from "@playwright/test";
import { baseURL, eraseData } from "./scenarios/support/env";

// 流すたびに前の結果を消すので、erase/ の結果は別に置き、先に流したほうの写真を残す。
const suffix = eraseData ? "-erase" : "";

export default defineConfig({
  testDir: "scenarios",
  testMatch: "**/*.scenario.ts",
  // erase/ は etcd のデータを消すので、KAIDOKU_ERASE_DATA=1 を指定したときは erase/ だけを、しないときはほかだけを動かす。
  testIgnore: eraseData ? "scenarios/*.scenario.ts" : "scenarios/erase/**",
  forbidOnly: true,
  outputDir: `scenarios/results${suffix}`,
  reporter: [
    ["list"],
    ["html", { open: "never", outputFolder: `scenarios/report${suffix}` }],
    ["json", { outputFile: `scenarios/report${suffix}/results.json` }],
  ],
  // クラスタは1つで、シナリオはその状態を変える（ビルドし直す、停止する、送信する）ので、1つずつ順に回す。
  workers: 1,
  fullyParallel: false,
  // ふつうのシナリオの上限。ビルドし直しや起動を待つシナリオは、test.setTimeout で自分の上限を決める。
  timeout: 15 * 60_000,
  expect: { timeout: 30_000 },
  globalSetup: "./scenarios/support/globalSetup.ts",
  use: {
    baseURL,
    // 押すものや入力するものがないときに、シナリオの上限まで待たずに、何を待っていたかを出して失敗する。
    actionTimeout: 60_000,
    navigationTimeout: 60_000,
    trace: "retain-on-failure",
    screenshot: "only-on-failure",
    video: "retain-on-failure",
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});
