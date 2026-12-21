# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: 04-trace.scenario.ts >> 送信の直後に全体図を見る
- Location: scenarios/04-trace.scenario.ts:225:1

# Error details

```
Error: 処理が通ったつながりが強調される

expect(received).toBe(expected) // Object.is equality

Expected: true
Received: false
```

# Page snapshot

```yaml
- generic [ref=e3]:
  - banner [ref=e4]:
    - generic [ref=e5]:
      - button "メニューを畳む" [expanded] [ref=e6]
      - link "kaidoku-dev" [ref=e11]:
        - /url: ""
      - generic [ref=e12]:
        - button "操作の一覧を開く" [ref=e13]
        - combobox "色調" [ref=e19]:
          - option "青みの灰色" [selected]
          - option "灰色"
          - option "暖かい灰色"
          - option "緑がかった灰色"
        - radiogroup "画面の色" [ref=e20]:
          - generic [ref=e22]:
            - radio "OS に合わせる"
            - generic [ref=e23]: OS に合わせる
          - generic [ref=e24]:
            - radio "明るい"
            - generic [ref=e25]: 明るい
          - generic [ref=e26]:
            - radio "暗い" [checked]
            - generic [ref=e27]: 暗い
  - navigation "ページ" [ref=e28]:
    - group "ゴール" [ref=e29]:
      - paragraph [aria-hidden] [ref=e30]: ゴール
      - link "ゴールの一覧" [ref=e31]:
        - /url: goals
      - link "データの送信" [ref=e38]:
        - /url: submit
      - link "トレース" [ref=e44]:
        - /url: traces
      - link "詳しく記録する関数" [ref=e51]:
        - /url: detailed-functions
    - group "クラスタ" [ref=e59]:
      - paragraph [aria-hidden] [ref=e60]: クラスタ
      - link "全体図" [ref=e61]:
        - /url: ""
  - main [ref=e76]:
    - generic [ref=e77]:
      - navigation "ゴール" [ref=e78]:
        - generic [ref=e80]: クラスタの様子を見る
      - generic [ref=e81]:
        - heading "全体図" [level=1] [ref=e82]
        - region "クラスタの操作" [ref=e83]:
          - generic [ref=e84]:
            - heading "クラスタの操作" [level=2] [ref=e85]
            - generic [ref=e86]:
              - button "クラスタを起動" [ref=e87]
              - button "クラスタを停止" [ref=e90]
              - button "データを初期化" [ref=e93]
            - paragraph [ref=e97]: "prepare-nodes: 完了"
        - generic [ref=e98]:
          - generic "処理の現在地" [ref=e99]:
            - text: "処理の現在地: etcd"
            - code [ref=e100]: go.etcd.io/etcd/server/v3/etcdserver/api/v3rpc.(*serverWatchStream).sendLoop
          - generic "コンポーネントの図" [ref=e101]:
            - application [ref=e102]:
              - generic [ref=e104]:
                - generic:
                  - generic:
                    - link "etcd etcd の状態 etcd の処理" [ref=e106] [cursor=pointer]:
                      - /url: "?component=etcd"
                      - strong [ref=e107]: etcd
                      - generic [ref=e108]:
                        - generic "etcd の状態" [ref=e109]: 起動中
                        - generic "etcd の処理" [ref=e111]: 処理が通過中
                    - link "kube-apiserver kube-apiserver の状態 kube-apiserver の処理" [ref=e113] [cursor=pointer]:
                      - /url: "?component=kube-apiserver"
                      - strong [ref=e114]: kube-apiserver
                      - generic [ref=e115]:
                        - generic "kube-apiserver の状態" [ref=e116]: 起動中
                        - generic "kube-apiserver の処理" [ref=e118]: 直前に通過
                    - link [ref=e120] [cursor=pointer]:
                      - /url: "?component=kube-controller-manager"
                      - strong [ref=e121]: kube-controller-manager
                      - generic "kube-controller-manager の状態" [ref=e123]: 起動中
                    - link [ref=e126] [cursor=pointer]:
                      - /url: "?component=kube-scheduler"
                      - strong [ref=e127]: kube-scheduler
                      - generic "kube-scheduler の状態" [ref=e129]: 起動中
                    - link [ref=e132] [cursor=pointer]:
                      - /url: "?component=kube-proxy"
                      - strong [ref=e133]: kube-proxy
                      - generic "kube-proxy の状態" [ref=e135]: 起動中
              - link "React Flow attribution" [ref=e138] [cursor=pointer]:
                - /url: https://reactflow.dev/?utm_source=attribution
                - text: React Flow
```

# Test source

```ts
  145 | 
  146 | test("Deployment を送信して、etcd での保存のステップを開く", async ({ page, request }) => {
  147 |   const errors = collectErrors(page);
  148 |   const name = `scn-etcd-${uniqueSuffix()}`;
  149 |   const resourceVersion = await sendFromUi(page, request, name);
  150 |   expect(resourceVersion).not.toBe("");
  151 |   const id = await traceIdOf(request, name);
  152 |   // 画面のステップの番号は、関係しない処理も含めた並びで振るので、同じ読み方で読む。
  153 |   const trace = await getTrace(request, id, true);
  154 | 
  155 |   // 作成した Deployment の resourceVersion と同じ revision の、etcd での保存のステップ。
  156 |   const value = (s: StepJson) =>
  157 |     etcdKeyRevisions(s).find((v) => v.endsWith(`/deployments/default/${name}@${resourceVersion}`));
  158 |   const save = stepsOf(trace, "etcd", "etcd-write").find((s) => value(s) !== undefined);
  159 |   expect(save, `revision ${resourceVersion} の etcd での保存のステップ`).toBeDefined();
  160 |   const saved = value(save as StepJson) as string;
  161 |   const write = stepsOf(trace, "kube-apiserver", "apiserver-etcd-write").find((s) =>
  162 |     etcdKeyRevisions(s).includes(saved),
  163 |   );
  164 |   expect(write, "同じキーと revision の kube-apiserver の書き込みのステップ").toBeDefined();
  165 | 
  166 |   await page.goto(`/traces/${encodeURIComponent(id)}/steps/${encodeURIComponent((save as StepJson).id)}`);
  167 |   await expect(page.getByLabel("ステップの概要")).toContainText("etcd");
  168 |   const links = page.getByRole("region", { name: "関連付け" });
  169 |   const fromWrite = links.getByRole("listitem", {
  170 |     name: `前のステップ ステップ ${stepOrder(trace, (write as StepJson).id)}`,
  171 |   });
  172 |   await expect(fromWrite).toContainText("kube-apiserver");
  173 |   await expect(fromWrite).toContainText("etcd-key-revision");
  174 |   // 根拠: etcd のキーと revision。revision は作成した Deployment の resourceVersion と一致する。
  175 |   const basis = fromWrite.getByRole("list", { name: "根拠" });
  176 |   await expect(basis).toContainText(`etcd のキー: ${saved.slice(0, saved.lastIndexOf("@"))}`);
  177 |   await expect(basis).toContainText(`revision: ${resourceVersion}`);
  178 |   // etcd のステップのスタックトレース、引数とローカル変数、ソースコードは、スタックと値の行のシナリオで確かめる。
  179 |   expect(errors).toEqual([]);
  180 | });
  181 | 
  182 | /** 全体図で見えたもの。captions は処理の現在地の表示の移り変わり、edgePassed と boxCurrent はつながりとコンポーネントが強調されたか。 */
  183 | interface PositionSeen {
  184 |   captions: string[];
  185 |   edgePassed: boolean;
  186 |   boxCurrent: boolean;
  187 | }
  188 | 
  189 | /** 全体図の、処理の現在地の表示と、強調したつながりの変化を集める。返す関数で、それまでに集めたものを読む。 */
  190 | async function watchPosition(page: Page): Promise<() => Promise<PositionSeen>> {
  191 |   await page.evaluate(() => {
  192 |     const seen = { captions: [] as string[], edgePassed: false, boxCurrent: false };
  193 |     (globalThis as unknown as { kaidokuSeen: typeof seen }).kaidokuSeen = seen;
  194 |     const record = () => {
  195 |       const caption = document.querySelector('[aria-label="処理の現在地"]')?.textContent ?? "";
  196 |       if (seen.captions.at(-1) !== caption) {
  197 |         seen.captions.push(caption);
  198 |       }
  199 |       if (document.querySelector(".react-flow__edge.passed") !== null) {
  200 |         seen.edgePassed = true;
  201 |       }
  202 |       if (document.querySelector('[data-position="current"]') !== null) {
  203 |         seen.boxCurrent = true;
  204 |       }
  205 |     };
  206 |     record();
  207 |     new MutationObserver(record).observe(document.body, {
  208 |       subtree: true,
  209 |       childList: true,
  210 |       characterData: true,
  211 |       attributes: true,
  212 |       attributeFilter: ["class", "data-position"],
  213 |     });
  214 |   });
  215 |   return () => page.evaluate(() => (globalThis as unknown as { kaidokuSeen: PositionSeen }).kaidokuSeen);
  216 | }
  217 | 
  218 | /** 処理の現在地の表示（「処理の現在地: etcd 関数」）から、コンポーネントの名前を取り出す。なしは除く。 */
  219 | function positionComponents(captions: readonly string[]): string[] {
  220 |   return captions.flatMap((c) =>
  221 |     deploymentPathComponents.filter((name) => c.startsWith(`処理の現在地: ${name}`)).slice(0, 1),
  222 |   );
  223 | }
  224 | 
  225 | test("送信の直後に全体図を見る", async ({ page, request }) => {
  226 |   const errors = collectErrors(page);
  227 |   const name = `scn-overview-${uniqueSuffix()}`;
  228 |   await waitIdle(request);
  229 |   await openOverview(page);
  230 |   const seen = await watchPosition(page);
  231 | 
  232 |   await submit(request, "create", deployment(name));
  233 |   created.push(name);
  234 |   await waitForTraceOf(request, name, "OPERATION_CREATE");
  235 | 
  236 |   // 順に強調される: 処理の現在地が4つのコンポーネントを移り、kube-scheduler は kube-controller-manager の後に来る
  237 |   // （Pod は kube-controller-manager が作ってから kube-scheduler に届く）。つながりも強調される。
  238 |   const { captions, edgePassed, boxCurrent } = await seen();
  239 |   expect(boxCurrent, "処理が通っているコンポーネントが強調される").toBe(true);
  240 |   const order = positionComponents(captions);
  241 |   for (const component of deploymentPathComponents) {
  242 |     expect(order, `処理の現在地に ${component} が出る`).toContain(component);
  243 |   }
  244 |   expect(order.indexOf("kube-scheduler")).toBeGreaterThan(order.indexOf("kube-controller-manager"));
> 245 |   expect(edgePassed, "処理が通ったつながりが強調される").toBe(true);
      |                                          ^ Error: 処理が通ったつながりが強調される
  246 |   expect(errors).toEqual([]);
  247 | });
  248 | 
  249 | /** 根拠のキーの種類ごとの、画面の名前（ui/src/pages/trace/stepView.ts の keyLabels）。 */
  250 | const basisLabels: Record<string, string> = {
  251 |   resourceVersion: "resourceVersion",
  252 |   "workqueue-key": "workqueue のキー",
  253 |   goroutine: "goroutine",
  254 |   "audit-id": "Audit-ID",
  255 |   uid: "UID",
  256 | };
  257 | 
  258 | /** 根拠のキーの、画面に出る「名前: 値」の文。etcd のキーと revision は、最後の @ で2つに分けて出る。 */
  259 | function basisTexts(kind: string, value: string): string[] {
  260 |   if (kind === "etcd-key-revision") {
  261 |     const at = value.lastIndexOf("@");
  262 |     return [`etcd のキー: ${value.slice(0, at)}`, `revision: ${value.slice(at + 1)}`];
  263 |   }
  264 |   return [`${basisLabels[kind] ?? kind}: ${value}`];
  265 | }
  266 | 
  267 | /** ステップのページで、関連付け link の行に、根拠の値の種類と値がすべて出ていることを確かめる。 */
  268 | async function expectLinkBasis(page: Page, trace: TraceJson, link: LinkJson): Promise<void> {
  269 |   await page.goto(`/traces/${encodeURIComponent(trace.id)}/steps/${encodeURIComponent(link.to)}`);
  270 |   const region = page.getByRole("region", { name: "関連付け" });
  271 |   const item = region
  272 |     .getByRole("listitem", { name: `前のステップ ステップ ${stepOrder(trace, link.from)}` })
  273 |     .filter({ hasText: `（ルール ${link.rule ?? ""}）` })
  274 |     .first();
  275 |   const basis = item.getByRole("list", { name: "根拠" });
  276 |   for (const key of link.basis ?? []) {
  277 |     for (const text of basisTexts(key.kind, key.value)) {
  278 |       await expect(basis).toContainText(text);
  279 |     }
  280 |   }
  281 |   // このステップのどの関連付けにも、根拠が1つ以上出ている。
  282 |   const all = region.getByRole("listitem", { name: /^(前|次)のステップ ステップ / });
  283 |   for (const one of await all.all()) {
  284 |     await expect(one.getByRole("list", { name: "根拠" }).getByRole("listitem").first()).toBeVisible();
  285 |   }
  286 | }
  287 | 
  288 | test("トレースのステップどうしの関連付けを開く", async ({ page, request }) => {
  289 |   const errors = collectErrors(page);
  290 |   const name = `scn-links-${uniqueSuffix()}`;
  291 |   const id = await sendFromApi(request, name);
  292 |   const trace = await getTrace(request, id, true);
  293 |   const links = trace.result?.links ?? [];
  294 |   expect(links.length).toBeGreaterThan(0);
  295 | 
  296 |   // 根拠の種類ごとに1つずつ、関連付けを開く。Audit-ID を根拠にするルールは組み込みにないので、ここでは出ない。
  297 |   const kinds = ["etcd-key-revision", "resourceVersion", "workqueue-key", "goroutine", "uid"];
  298 |   for (const kind of kinds) {
  299 |     const link = links.find((l) => (l.basis ?? []).some((b) => b.kind === kind));
  300 |     expect(link, `根拠が ${kind} の関連付け`).toBeDefined();
  301 |     await expectLinkBasis(page, trace, link as LinkJson);
  302 |   }
  303 |   expect(errors).toEqual([]);
  304 | });
  305 | 
  306 | test("送信中に起きるリースの更新などの処理を確認する", async ({ page, request }) => {
  307 |   const errors = collectErrors(page);
  308 |   const name = `scn-related-${uniqueSuffix()}`;
  309 |   const id = await sendFromApi(request, name);
  310 |   const related = await getTrace(request, id);
  311 |   const all = await getTrace(request, id, true);
  312 |   const unrelated = all.result?.unrelated ?? [];
  313 | 
  314 |   // 送信のあいだにリースの更新が起きている（関係しない処理も含めて読むと、リースのキーのステップがある）。
  315 |   expect((all.steps ?? []).some((s) => mentions(s, "/leases/"))).toBe(true);
  316 |   // デフォルトの読み方（画面のデフォルトと同じ）では、リースのステップはなく、関係しない処理はすべて除かれている。
  317 |   expect((related.steps ?? []).filter((s) => mentions(s, "/leases/"))).toEqual([]);
  318 |   expect((related.steps ?? []).filter((s) => unrelated.includes(s.id))).toEqual([]);
  319 | 
  320 |   // 画面: 関係しない処理を隠したことと、その数が出て、並ぶステップは関係する処理だけ。
  321 |   await page.goto(`/traces/${encodeURIComponent(id)}`);
  322 |   await expect(page.getByLabel("記録の状態")).toContainText("完了");
  323 |   await expect(page.getByLabel("関係しない処理")).toContainText(
  324 |     `送信したデータに関係しない処理 ${unrelated.length} 件を隠しています。`,
  325 |   );
  326 |   const shownSteps = page.getByRole("listitem", { name: /^ステップ \d+$/ });
  327 |   await expect(shownSteps).toHaveCount(related.steps?.length ?? 0);
  328 |   await expect(page.getByLabel("関係しない", { exact: true })).toHaveCount(0);
  329 |   // 出すと、関係しない処理が薄い行で加わる。
  330 |   await page.getByRole("button", { name: "関係しない処理も出す" }).click();
  331 |   await expect(page.getByLabel("関係しない", { exact: true })).toHaveCount(unrelated.length);
  332 |   expect(errors).toEqual([]);
  333 | });
  334 | 
  335 | /** a と b のトレースが同じ形であること（API の応答で数え、画面の比較でも数がすべて同じと出る）。 */
  336 | async function expectSameShape(page: Page, request: APIRequestContext, a: string, b: string): Promise<void> {
  337 |   const ta = await getTrace(request, a);
  338 |   const tb = await getTrace(request, b);
  339 |   expect(shapeDiff(shapeOf(ta), shapeOf(tb)), `${a} と ${b} の形の違い`).toEqual([]);
  340 |   await page.goto(`/traces/compare?${new URLSearchParams({ a, b }).toString()}`);
  341 |   await expect(page.getByLabel("比べた結果")).toHaveText("ステップの種類ごとの数がすべて同じです。");
  342 | }
  343 | 
  344 | test("名前だけを変えた Deployment を5回送信する", async ({ page, request }) => {
  345 |   const errors = collectErrors(page);
```