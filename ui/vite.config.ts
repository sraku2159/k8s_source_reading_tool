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
  resolve: {
    alias: [
      // monaco-yaml の worker が使う monaco-worker-manager は、monaco-editor の古いパス（esm/vs/...）を import する。
      // monaco-editor 0.56 からは package.json の exports でパスの頭の esm/vs/ を省く形になったので、読み替える。
      { find: /^monaco-editor\/esm\/vs\/(.*)$/, replacement: "monaco-editor/$1" },
    ],
  },
  build: { outDir, emptyOutDir: true },
  server: { host: "127.0.0.1", strictPort: true },
  preview: { host: "127.0.0.1", strictPort: true },
  test: {
    environment: "jsdom",
    // jsdom にない、部品ライブラリが使うブラウザの API を足す。
    setupFiles: ["src/testing/setup.ts"],
    // monaco-worker-manager は monaco-editor の古いパスを import するので、Node で読むときも上の読み替えを通す
    // （yamlWorker.contract.test.ts）。
    server: { deps: { inline: ["monaco-worker-manager", "monaco-yaml"] } },
  },
});
