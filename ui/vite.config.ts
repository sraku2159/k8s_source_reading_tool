import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

// ui/ は別の Go モジュールなので、go:embed できるよう、出力先をルートのモジュールの中にする
// （internal/adapter/httpapi/web）。
const outDir = "../internal/adapter/httpapi/web/dist";

// UI は localhost だけで待ち受ける（要件の「実装方針」）。
export default defineConfig({
  plugins: [
    react(),
    {
      // 出力先を空にしても go:embed のディレクトリが空にならないよう、.gitkeep を出力に含める。
      name: "keep-embed-dir",
      generateBundle() {
        this.emitFile({ type: "asset", fileName: ".gitkeep", source: "" });
      },
    },
  ],
  build: { outDir, emptyOutDir: true },
  server: { host: "127.0.0.1", strictPort: true },
  preview: { host: "127.0.0.1", strictPort: true },
  test: {
    environment: "jsdom",
  },
});
