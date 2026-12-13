// すべてのシナリオの前に1回だけ動く。UI が開けることを確かめ、クラスタを起動して4つが動くまで待つ。
import { request, type FullConfig } from "@playwright/test";
import { ensureClusterRunning } from "./cluster";

export default async function globalSetup(config: FullConfig): Promise<void> {
  const baseURL = config.projects[0]?.use.baseURL;
  const ctx = await request.newContext({ baseURL });
  try {
    const res = await ctx.get("/");
    if (!res.ok()) {
      throw new Error(`UI を開けません（${baseURL}）: ${res.status()}。kaidoku-dev up を済ませてください。`);
    }
    await ensureClusterRunning(ctx);
  } finally {
    await ctx.dispose();
  }
}
