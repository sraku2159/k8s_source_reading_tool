// ブラウザのテスト（Playwright）用のビルドの設定。本番の設定（vite.config.ts）に、入口と出力先だけを足す。
// 本番と同じくビルドしたものを vite preview で出して確かめる（worker の読み替えなど、ビルドでしか起きないことも見るため）。
import { defineConfig, mergeConfig } from "vitest/config";
import base from "./vite.config.ts";

export default mergeConfig(
  base,
  defineConfig({
    build: {
      outDir: "e2e/dist",
      emptyOutDir: true,
      rolldownOptions: { input: "e2e/app/index.html" },
    },
  }),
);
