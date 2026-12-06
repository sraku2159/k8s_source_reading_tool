import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

// UI は localhost だけで待ち受ける（要件の「実装方針」）。
export default defineConfig({
  plugins: [react()],
  server: { host: "127.0.0.1", strictPort: true },
  preview: { host: "127.0.0.1", strictPort: true },
  test: {
    environment: "jsdom",
  },
});
