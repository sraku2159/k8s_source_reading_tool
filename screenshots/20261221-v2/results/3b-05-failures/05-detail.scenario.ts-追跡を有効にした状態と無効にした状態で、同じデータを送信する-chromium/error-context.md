# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: 05-detail.scenario.ts >> 追跡を有効にした状態と無効にした状態で、同じデータを送信する
- Location: scenarios/05-detail.scenario.ts:518:1

# Error details

```
Test timeout of 4200000ms exceeded.
```

```
Error: locator.fill: Test timeout of 4200000ms exceeded.
Call log:
  - waiting for getByRole('form', { name: '追跡のオーバーヘッドを測る' }).getByLabel(/それぞれ送る回数/)

```

# Test source

```ts
  430 | test("追跡したまま、観測する箇所を1つ足して、Deployment を送信する", async ({ page, request }) => {
  431 |   const errors = collectErrors(page);
  432 |   const name = newName("detail-probe-add");
  433 |   const id = `scenario-added-${uniqueSuffix()}`;
  434 |   // 組み込みの定義にない、syncDeployment から呼ばれる関数の入口。送った Deployment を指す値を取り出す。
  435 |   const addedFn = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).getReplicaSetsForDeployment";
  436 |   await waitNoRecording(request);
  437 |   // 先に記録を始め、記録の途中に足す（足した変更はその記録にすぐ反映される）。
  438 |   const { traceId = "" } = await call<{ traceId?: string }>(request, "TraceService", "StartRecording");
  439 |   // 足してから確かめるまで、kube-controller-manager の状態を1秒ごとに取り続ける（起動し直せば running 以外を通る）。
  440 |   const sampler = sampleStates(request);
  441 |   try {
  442 |     await page.goto(`/components/${kcm}/probes`);
  443 |     await expect(page.getByRole("heading", { name: "観測する箇所", exact: true })).toBeVisible();
  444 |     await addProbe(page, id, addedFn, [
  445 |       ["namespace", "d.ObjectMeta.Namespace"],
  446 |       ["name", "d.ObjectMeta.Name"],
  447 |     ]);
  448 |     await expect(page.getByRole("status")).toHaveText(`${id} を足しました。`);
  449 |     await expect(page.getByLabel("反映できなかった変更")).toHaveCount(0);
  450 |     await expect(page.getByRole("listitem", { name: id, exact: true })).toContainText("足したもの");
  451 | 
  452 |     // 記録の途中のまま送ると、足した箇所のステップがそのトレースに加わる。
  453 |     await submit(request, "create", deployment(name, 1));
  454 |     await page.goto(traceUrl(traceId));
  455 |     await expect(stepRows(page).filter({ hasText: addedFn }).first()).toBeVisible({ timeout: 5 * 60_000 });
  456 |     await tryCall(request, "TraceService", "StopRecording");
  457 |     await openFinishedTrace(page, traceId);
  458 |     // 足した箇所には関連付けのルールがないので、記録を止めて関連付けが決まると「ステップ」の一覧から外れ、
  459 |     // 最後の「関連付けられなかった処理」に入る（docs/requirements.md の「関連付けられなかった処理」）。
  460 |     const unmatched = page.getByRole("region", { name: "関連付けられなかった処理" });
  461 |     await expect(unmatched.getByRole("listitem").filter({ hasText: addedFn }).first()).toBeVisible();
  462 | 
  463 |     // プロセスを止めず、起動し直していない（起動し直しのマークがなく、状態がずっと running のまま）。
  464 |     await expect(restartMarks(page)).toHaveCount(0);
  465 |     expect([...statesOf(await sampler.stop(), kcm)], `${kcm} の状態`).toEqual(["running"]);
  466 | 
  467 |     // 元に戻す（足した定義は「外す」で消える）。
  468 |     await page.goto(`/components/${kcm}/probes`);
  469 |     await page.getByRole("button", { name: `${id} を外す` }).click();
  470 |     await expect(page.getByRole("status")).toHaveText(`${id} を外しました。`);
  471 |     await expect(page.getByRole("listitem", { name: id, exact: true })).toHaveCount(0);
  472 |   } finally {
  473 |     // 確かめで止めていれば2回目は何もしない。途中で投げたときも、状態を取り続けないように止める。
  474 |     await sampler.stop().catch(() => []);
  475 |     await tryCall(request, "TraceService", "StopRecording");
  476 |     await tryCall(request, "ProbeService", "RemoveProbe", { component: kcm, id });
  477 |   }
  478 |   expect(errors).toEqual([]);
  479 | });
  480 | 
  481 | test("観測する箇所を1つ外して、Deployment を送信する", async ({ page, request }) => {
  482 |   const errors = collectErrors(page);
  483 |   const name = newName("detail-probe-remove");
  484 |   // kube-scheduler の schedulingCycle を外すと、そこから assume への関連付け（Pod の UID）が切れる。assume は
  485 |   // 送った Deployment の Pod を指すので、消えずに「関連付けられなかった処理」に出る（0016 の決まり）。
  486 |   const removed = "scheduler-scheduling-cycle";
  487 |   try {
  488 |     await page.goto(`/components/${scheduler}/probes`);
  489 |     const item = page.getByRole("listitem", { name: removed, exact: true });
  490 |     await item.getByRole("button", { name: `${removed} を外す` }).click();
  491 |     await expect(page.getByRole("status")).toHaveText(`${removed} を外しました。`);
  492 |     await expect(item).toContainText("外している");
  493 | 
  494 |     const trace = await submitAndWait(request, name);
  495 |     await openFinishedTrace(page, trace.id);
  496 |     await expect(stepRows(page).filter({ hasText: "(*Scheduler).schedulingCycle" })).toHaveCount(0);
  497 |     const unmatched = page.getByRole("region", { name: "関連付けられなかった処理" });
  498 |     await expect(unmatched.getByRole("heading", { name: "関連付けられなかった処理" })).toBeVisible();
  499 |     await expect(unmatched.getByRole("listitem").filter({ hasText: "(*Scheduler).assume" }).first()).toBeVisible();
  500 | 
  501 |     // 元に戻す（組み込みの定義は「戻す」で戻る）。
  502 |     await page.goto(`/components/${scheduler}/probes`);
  503 |     await item.getByRole("button", { name: `${removed} を戻す` }).click();
  504 |     await expect(page.getByRole("status")).toHaveText(`${removed} を戻しました。`);
  505 |     await expect(item).not.toContainText("外している");
  506 |   } finally {
  507 |     await tryCall(request, "ProbeService", "RestoreProbe", { component: scheduler, id: removed });
  508 |   }
  509 |   expect(errors).toEqual([]);
  510 | });
  511 | 
  512 | // 追跡の負荷（#396）。送信の画面の「追跡のオーバーヘッドを測る」で、同じマニフェストを追跡しないで N 回、追跡して N 回送り、
  513 | // 結果のトレースに差の中央値と幅が出ることを確かめる。閾値はフェーズ1の計測結果で決めるので、ここでは値が出ることと、
  514 | // 測るために作ったオブジェクトが残らないことだけを見る。それぞれ送る回数は KAIDOKU_OVERHEAD_RUNS（デフォルト 15。#396 で
  515 | // 決めた組の数。6 回以上で差の中央値の95%信頼区間が出る）。1回ごとに作成と削除を追跡なしとありで4回待つので、回数に比例して長くなる。
  516 | const overheadRuns = Number(process.env.KAIDOKU_OVERHEAD_RUNS ?? 15);
  517 | 
  518 | test("追跡を有効にした状態と無効にした状態で、同じデータを送信する", async ({ page, request }) => {
  519 |   test.setTimeout(10 * 60_000 + overheadRuns * 4 * 60_000);
  520 |   const errors = collectErrors(page);
  521 |   const name = newName("detail-overhead");
  522 |   await waitNoRecording(request);
  523 | 
  524 |   await openKind(page, "apps/v1 Deployment");
  525 |   await replaceEditorLine(page, /^\s*name:\s*web$/, `name: ${name}`);
  526 |   await replaceEditorLine(page, /^\s*replicas:\s*\d+$/, "replicas: 1");
  527 |   await replaceEditorLine(page, /^\s*image:\s*\S+$/, "image: registry.k8s.io/pause:3.10");
  528 | 
  529 |   const form = page.getByRole("form", { name: "追跡のオーバーヘッドを測る" });
> 530 |   await form.getByLabel(/それぞれ送る回数/).fill(String(overheadRuns));
      |                                     ^ Error: locator.fill: Test timeout of 4200000ms exceeded.
  531 |   await form.getByRole("button", { name: "測る" }).click();
  532 |   const state = form.getByLabel("オーバーヘッドの測定の状態");
  533 |   await expect(state).toContainText(`${name} を ${overheadRuns} 回ずつ送って測っています`);
  534 |   // 測っている途中は、送信も測定も押せない。
  535 |   await expect(page.getByRole("form", { name: "送信" }).getByRole("button", { name: "送信" })).toBeDisabled();
  536 |   await expect(form.getByRole("button", { name: "測る" })).toBeDisabled();
  537 | 
  538 |   await expect(state).toContainText(`${name} を ${overheadRuns} 回ずつ送って測り終えました`, {
  539 |     timeout: overheadRuns * 4 * 60_000,
  540 |   });
  541 |   const measured = await call<{ traceId?: string }>(request, "TraceService", "GetOverheadMeasurement", {});
  542 |   expect(measured.traceId).toBeTruthy();
  543 |   const traceId = measured.traceId as string;
  544 | 
  545 |   // 結果のトレースに、差のまとめと、追跡したときとしないときの中央値が出る。
  546 |   await state.getByRole("link", { name: `結果のトレース ${traceId}` }).click();
  547 |   await expect(page).toHaveURL(new RegExp(`${traceUrl(traceId)}$`));
  548 |   const summary = page.getByRole("region", { name: "追跡のオーバーヘッド" });
  549 |   await expect(summary).toBeVisible();
  550 |   // 行の名前が部分一致で重ならないよう（「差の中央値」と「時間の差の中央値」など）、完全一致で探す。
  551 |   const exact = (text: string) => new RegExp(`^${text.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}$`);
  552 |   const row = (label: string) =>
  553 |     summary
  554 |       .locator("dt")
  555 |       .filter({ hasText: exact(label) })
  556 |       .locator("xpath=following-sibling::dd[1]");
  557 |   await expect(row("送った回数")).toHaveText(`それぞれ ${overheadRuns} 回`);
  558 |   for (const label of [
  559 |     "時間の差の中央値",
  560 |     "差の四分位範囲（25%〜75%）",
  561 |     "追跡したときの時間の中央値",
  562 |     "追跡しないときの時間の中央値",
  563 |   ]) {
  564 |     await expect(row(label)).not.toContainText("不明");
  565 |   }
  566 |   if (overheadRuns >= 6) {
  567 |     await expect(row("差の中央値の95%信頼区間")).not.toContainText("出せません");
  568 |   }
  569 | 
  570 |   // API でも、組ごとの値がトレースに残っている。
  571 |   const res = await call<{
  572 |     trace: { overheadSummary?: Record<string, unknown>; result?: { overhead?: { runs?: unknown[] } } };
  573 |   }>(request, "TraceService", "GetTrace", { id: traceId });
  574 |   expect(res.trace.overheadSummary).toBeTruthy();
  575 |   expect(res.trace.result?.overhead?.runs ?? []).toHaveLength(overheadRuns);
  576 | 
  577 |   // 測るために作ったオブジェクト（untraced-N-名前、traced-N-名前）は残らない。
  578 |   const left = kubectl(["get", "deployments", "-n", "default", "-o", "name"])
  579 |     .split("\n")
  580 |     .map((l) => l.trim().replace(/^deployment\.apps\//, ""))
  581 |     .filter((n) => n.endsWith(`-${name}`) && /^(un)?traced-\d+-/.test(n));
  582 |   expect(left).toEqual([]);
  583 |   expect(errors).toEqual([]);
  584 | });
  585 | 
```