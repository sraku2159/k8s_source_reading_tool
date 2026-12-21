# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: 05-detail.scenario.ts >> ブラウザから etcd の `(*EtcdServer).Txn` にブレークポイントを設定して、Deployment を送信する
- Location: scenarios/05-detail.scenario.ts:317:1

# Error details

```
Error: expect(received).toEqual(expected) // deep equality

- Expected  - 1
+ Received  + 3

- Array []
+ Array [
+   "Failed to load resource: the server responded with a status of 400 (Bad Request)",
+ ]
```

# Test source

```ts
  259 |     await expect(page.getByRole("status")).toHaveText(`${syncDeploymentShort} を外しました。`);
  260 |     await expect(item).toHaveCount(0);
  261 |   } finally {
  262 |     await tryCall(request, "DetailedFunctionService", "RemoveDetailedFunction", {
  263 |       component: kcm,
  264 |       function: syncDeploymentFn,
  265 |     });
  266 |   }
  267 |   expect(errors).toEqual([]);
  268 | 
  269 |   // まだ main にない部分（#372。fork で取るスナップショット）。指定は画面と API で持てるが、
  270 |   // 記録はまだ指定を使わず、観測した関数のフレームの値しか記録しない（eBPF の方式は呼び出し元のフレームの値を読まない）。
  271 |   // 手で確かめる手順（#372 が入ってから）:
  272 |   //   1. 詳しく記録する関数のページで、kube-controller-manager の syncDeployment を指定する。
  273 |   //   2. Deployment を送り、トレースの syncDeployment のステップを開く。
  274 |   //   3. 関数の流れの「すべてのフレーム」（呼び出し元の worker、processNextWorkItem なども）に「引数とローカル変数」が
  275 |   //      出ること。interface の値（ctx など）に具象型が「型 (具象型)」の形で出ること。ポインタ（dc など）を開くと、
  276 |   //      指す先の構造体のフィールドまで開け、syncDeployment の中で読んだ Deployment が *apps.Deployment として見えること。
  277 |   //   4. 外すと、次の送信からは観測した関数のフレームの値だけに戻ること。
  278 |   test.fixme(true, "#372: 詳しく記録する関数の全フレームの値（fork で取るスナップショット）はまだ画面で見られない");
  279 | });
  280 | 
  281 | test("ブラウザから syncDeployment にブレークポイントを設定して、Deployment を送信する", async ({ page, request }) => {
  282 |   test.setTimeout(30 * 60_000);
  283 |   const errors = collectErrors(page);
  284 |   const name = newName("detail-bp-sync");
  285 |   try {
  286 |     await waitNoRecording(request);
  287 |     await setBreakpoint(page, kcm, syncDeploymentFn);
  288 |     await submit(request, "create", deployment(name, 1));
  289 |     // ほかの Deployment の sync で止まったら続きを実行し、送ったものの sync で止まるのを待つ。
  290 |     await waitStopMatching(request, kcm, (stack) => topArgText(stack, "key").includes(`default/${name}`));
  291 | 
  292 |     // 止まった場所、スタック、値をその場で確かめる。
  293 |     const stop = page.getByRole("listitem", { name: `止まっている ${kcm}` });
  294 |     await expect(stop).toContainText(syncDeploymentFn);
  295 |     const stack = stop.getByRole("list", { name: `${kcm} のスタック` });
  296 |     await expect(stack).toBeVisible({ timeout: 60_000 });
  297 |     await openFrameValues(stack, syncDeploymentShort);
  298 |     await expect(argItem(stack, "key")).toContainText(`default/${name}`);
  299 | 
  300 |     // 続きを実行し、ブレークポイントを外す（その後の sync でまた止めないため）。
  301 |     await stop.getByRole("button", { name: "続ける" }).click();
  302 |     await clearBreakpointInUi(page, request, kcm, syncDeploymentFn);
  303 |     await expectNothingStopped(page);
  304 | 
  305 |     // 残りの処理が進み、トレースが最後（kube-scheduler の binding）まで表示される。
  306 |     const trace = await waitForTrace(request, name);
  307 |     await openFinishedTrace(page, trace.id);
  308 |     await expect(bindRows(page)).toHaveCount(1);
  309 |   } finally {
  310 |     await releaseBreakpoints(request, kcm, syncDeploymentFn);
  311 |     // 長く止めるとリーダーを失って起動し直すことがあるので、動いているのを確かめてから次に進む。
  312 |     await waitRunning(request);
  313 |   }
  314 |   expect(errors).toEqual([]);
  315 | });
  316 | 
  317 | test("ブラウザから etcd の `(*EtcdServer).Txn` にブレークポイントを設定して、Deployment を送信する", async ({
  318 |   page,
  319 |   request,
  320 | }) => {
  321 |   test.setTimeout(30 * 60_000);
  322 |   const errors = collectErrors(page);
  323 |   const name = newName("detail-bp-etcd");
  324 |   try {
  325 |     await waitNoRecording(request);
  326 |     await setBreakpoint(page, "etcd", etcdTxnFn);
  327 |     // etcd が止まると、送信の応答は続きを実行するまで返らないので、待たずに送る。
  328 |     // Txn はリースの更新などでも呼ばれるので、最初の止まりが送ったものの書き込みとは限らない（どれでも etcd の中で止まる）。
  329 |     const submitted = submitSlowly(request, name);
  330 |     await waitStopMatching(request, "etcd", () => true);
  331 | 
  332 |     // etcd の中で止まり、etcd のソースコード、スタック、値をその場で確かめる。
  333 |     const stop = page.getByRole("listitem", { name: "止まっている etcd" });
  334 |     await expect(stop).toContainText(etcdTxnFn);
  335 |     const stack = stop.getByRole("list", { name: "etcd のスタック" });
  336 |     await expect(stack).toBeVisible({ timeout: 60_000 });
  337 |     await stack
  338 |       .getByRole("button", { name: `${etcdTxnShort} のソースコード` })
  339 |       .first()
  340 |       .click();
  341 |     const source = stack.getByRole("region", { name: "ソースコード" }).first();
  342 |     await expect(source).toContainText("v3_server.go", { timeout: 60_000 });
  343 |     await expect(source).toContainText("Txn(");
  344 |     await openFrameValues(stack, etcdTxnShort);
  345 |     await expect(argItem(stack, "r")).toBeVisible();
  346 | 
  347 |     // 続きを実行し、ブレークポイントを外すと、残りの処理が進む。
  348 |     await stop.getByRole("button", { name: "続ける" }).click();
  349 |     await clearBreakpointInUi(page, request, "etcd", etcdTxnFn);
  350 |     await expectNothingStopped(page);
  351 |     expect(await submitted).toBe(200);
  352 |     const trace = await waitForTrace(request, name);
  353 |     await openFinishedTrace(page, trace.id);
  354 |     await expect(bindRows(page)).toHaveCount(1);
  355 |   } finally {
  356 |     await releaseBreakpoints(request, "etcd", etcdTxnFn);
  357 |     await waitRunning(request);
  358 |   }
> 359 |   expect(errors).toEqual([]);
      |                  ^ Error: expect(received).toEqual(expected) // deep equality
  360 | });
  361 | 
  362 | test("Deployment を送信している最中に、ブラウザからスナップショットを取る", async ({ page, request }) => {
  363 |   test.setTimeout(40 * 60_000);
  364 |   const errors = collectErrors(page);
  365 |   const name = newName("detail-snap");
  366 |   await page.goto("/snapshots");
  367 |   await expect(page.getByRole("heading", { name: "スナップショット", exact: true })).toBeVisible();
  368 |   await waitNoRecording(request);
  369 |   await submit(request, "create", deployment(name, 3));
  370 |   await page.getByRole("button", { name: "スナップショットを取る" }).click();
  371 | 
  372 |   // 止めた時間が出て、記録中のトレースにマークが付く（送信の最中に取れた）。
  373 |   const result = page.getByLabel("スナップショットの結果");
  374 |   await expect(result).toContainText("止めた時間", { timeout: 5 * 60_000 });
  375 |   await expect(result).toContainText("にスナップショットのマークを付けました");
  376 |   const snapshotId = /スナップショット (\S+) を取りました/.exec(await result.innerText())?.[1] ?? "";
  377 |   expect(snapshotId).not.toBe("");
  378 | 
  379 |   // すべてのコンポーネントのダンプが、1つのスナップショット（同じ瞬間）として並ぶ。
  380 |   const item = snapshotItem(page, snapshotId);
  381 |   await expect(item).toContainText("止めた時間");
  382 |   for (const c of components) {
  383 |     await expect(item.getByRole("link", { name: `${c} のダンプの goroutine を見る` })).toBeVisible();
  384 |   }
  385 | 
  386 |   // リースは切れず（起動し直しのマークがない）、送信の処理は最後まで進み、トレースも最後まで表示される。
  387 |   const trace = await waitForTrace(request, name);
  388 |   await openFinishedTrace(page, trace.id);
  389 |   await expect(page.getByRole("listitem", { name: `スナップショット ${snapshotId}` })).toBeVisible();
  390 |   await expect(restartMarks(page)).toHaveCount(0);
  391 |   await expect(bindRows(page)).toHaveCount(3);
  392 | 
  393 |   // 各コンポーネントの goroutine の一覧、スタック、引数とローカル変数を開ける。
  394 |   for (const c of components) {
  395 |     await openDump(page, snapshotId, c);
  396 |   }
  397 |   expect(errors).toEqual([]);
  398 | });
  399 | 
  400 | test("スナップショットを UI から消す", async ({ page, request }) => {
  401 |   const errors = collectErrors(page);
  402 |   const name = newName("detail-snap-del");
  403 |   const { snapshotId, traceId } = await snapshotWhileSubmitting(request, name);
  404 |   for (const c of components) {
  405 |     expect(boxHasSnapshot(c, snapshotId), `${c} のコンテナにダンプがありません`).toBe(true);
  406 |   }
  407 | 
  408 |   // 消すボタンは1度押すと確かめに変わり、もう1度押すと消す。
  409 |   await page.goto("/snapshots");
  410 |   const item = snapshotItem(page, snapshotId);
  411 |   await item.getByRole("button", { name: "消す", exact: true }).click();
  412 |   await expect(item.getByLabel("削除の確認")).toContainText("トレースは残ります");
  413 |   await item.getByRole("button", { name: "消してよい" }).click();
  414 |   await expect(item).toHaveCount(0);
  415 |   await expect(page.getByRole("alert", { name: "削除の失敗" })).toHaveCount(0);
  416 | 
  417 |   // 目録から除かれ、各コンテナのデータ置き場からも消える。
  418 |   expect(await snapshotIds(request)).not.toContain(snapshotId);
  419 |   for (const c of components) {
  420 |     expect(boxHasSnapshot(c, snapshotId), `${c} のコンテナにダンプが残っています`).toBe(false);
  421 |   }
  422 | 
  423 |   // トレースは残る（マークも残る）。
  424 |   await waitForTrace(request, name);
  425 |   await openFinishedTrace(page, traceId);
  426 |   await expect(page.getByRole("listitem", { name: `スナップショット ${snapshotId}` })).toBeVisible();
  427 |   expect(errors).toEqual([]);
  428 | });
  429 | 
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
```