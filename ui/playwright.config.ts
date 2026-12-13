// ブラウザのテスト（Playwright）の設定。Chromium と WebKit の両方で回す。
// 先に npm run test:e2e がテスト用のビルド（vite.e2e.config.ts）を作り、ここでは vite preview でそれを出す。
// ブラウザは各自 npx playwright install で入れる（通常の CI では回さない）。
import { defineConfig, devices } from "@playwright/test";

const port = 4179;

export default defineConfig({
  testDir: "e2e/tests",
  testMatch: "**/*.e2e.ts",
  forbidOnly: Boolean(process.env.CI),
  outputDir: "e2e/results",
  reporter: [["list"], ["html", { open: "never", outputFolder: "e2e/report" }]],
  // Monaco と worker の起動に時間がかかるので、表示を待つ時間を長めにする。
  expect: { timeout: 15_000 },
  use: {
    baseURL: `http://127.0.0.1:${port}`,
    trace: "retain-on-failure",
  },
  projects: [
    { name: "chromium", use: { ...devices["Desktop Chrome"] } },
    { name: "webkit", use: { ...devices["Desktop Safari"] } },
  ],
  webServer: {
    command: `npx vite preview --config vite.e2e.config.ts --port ${port}`,
    url: `http://127.0.0.1:${port}/e2e/app/index.html`,
    reuseExistingServer: false,
  },
});
