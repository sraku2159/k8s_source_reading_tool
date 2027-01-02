// トレースを選んでまとめて消す操作を、本物の kaidoku-dev で確かめる（docs/decisions/0029-source-edit-versions.md の「トレースを手で
// 消す」）。消すのは、このテストが作ったトレースだけ。名前で絞り込んでから選び、消す前の確認に出る件数が合わなければ、消さずに失敗にする。
import { expect, test, type APIRequestContext, type Page } from "@playwright/test";
import { call, cleanUp, cleanUpStep, submit, traces } from "./support/api";
import { captures, syncDeploymentFn, withDetailedFunction } from "./support/detail";
import { deployment } from "./support/manifests";
import { collectErrors, testName } from "./support/page";
import { rpc } from "./support/rpc";
import { deleteDeployments } from "./support/submit";
import { recording, waitForTraceOf, waitIdle } from "./support/trace";

const created: string[] = [];

test.afterEach(async ({ request }) => {
  await cleanUpStep(() => waitIdle(request));
  deleteDeployments(created.splice(0));
});

async function record(request: APIRequestContext, name: string): Promise<string> {
  await waitIdle(request);
  created.push(name);
  await submit(request, "create", deployment(name, 1));
  return (await waitForTraceOf(request, name, "OPERATION_CREATE")).id;
}

const cards = (page: Page) => page.getByRole("list", { name: "トレース", exact: true }).getByRole("listitem");

/** 一覧を prefix で絞り込み、count 件になったことを確かめて、すべて選び、消す前の確認を開く。 */
async function confirmAll(page: Page, prefix: string, count: number) {
  await page.getByRole("textbox", { name: "名前で絞り込む" }).fill(prefix);
  await expect(cards(page)).toHaveCount(count);
  await page.getByRole("button", { name: `表示中の ${count} 件をすべて選ぶ` }).click();
  await page.getByRole("button", { name: "消す前の確認を開く" }).click();
  return page.getByRole("dialog");
}

test("トレースを名前で絞り込んでまとめて消すと、ゴールに結んだものだけが残り、スナップショットも消える", async ({
  page,
  request,
}) => {
  const errors = collectErrors(page);
  const prefix = testName("delete");
  const kcm = "kube-controller-manager";
  await withDetailedFunction(request, kcm, syncDeploymentFn, async () => {
    const linked = await record(request, `${prefix}-linked`);
    const before = new Set((await captures(request)).map((c) => c.id));
    await call(
      request,
      rpc("DetailedFunctionService", "SetDetailedFunction", {
        function: { component: kcm, function: syncDeploymentFn, limit: 1 },
      }),
    );
    const withCapture = await record(request, `${prefix}-capture`);
    const taken = (await captures(request)).map((c) => c.id).filter((id) => !before.has(id));
    expect(taken, "関数の入口のスナップショットが1つ取れる").toHaveLength(1);
    const title = `${prefix} のゴール`;
    const goal = await call<{ id: string }>(
      request,
      rpc("GoalService", "CreateGoal", { goal: { title, traces: [linked] } }),
    );
    try {
      const all = (await traces(request)).length;
      await page.goto("/traces");
      const dialog = await confirmAll(page, prefix, 2);
      await expect(dialog.getByRole("region", { name: "消えるもの" })).toContainText(
        /選んだ 2 件のうち、1 件を消します。.*関数の入口で取ったスナップショット 1 個/,
      );
      await expect(dialog.getByRole("region", { name: "残すもの" })).toContainText(`「${title}」`);
      await expect(dialog.getByRole("button", { name: "消さない" })).toBeFocused();
      await dialog.getByRole("button", { name: "1 件を消す" }).click();
      await expect(dialog.getByRole("status")).toContainText(
        "1 件のトレースを消しました。関数の入口で取ったスナップショットも 1 個消しました。",
      );
      await dialog.getByRole("button", { name: "閉じる" }).click();
      await expect(cards(page)).toHaveCount(1);

      const left = (await traces(request)).map((t) => t.id);
      expect(left).toHaveLength(all - 1);
      expect(left).toContain(linked);
      expect(left).not.toContain(withCapture);
      expect((await captures(request)).map((c) => c.id)).not.toContain(taken[0]);
    } finally {
      await cleanUp(request, rpc("GoalService", "DeleteGoal", { id: goal.id }));
    }
  });

  // ゴールを消すと、残したトレースも消せる。
  await page.goto("/traces");
  const dialog = await confirmAll(page, prefix, 1);
  await dialog.getByRole("button", { name: "1 件を消す" }).click();
  await expect(dialog.getByRole("status")).toContainText("1 件のトレースを消しました。");
  expect(errors).toEqual([]);
});

test("記録の途中のトレースは消さず、記録が終わると消せる", async ({ page, request }) => {
  const errors = collectErrors(page);
  await waitIdle(request);
  const name = testName("delete-recording");
  created.push(name);
  await submit(request, "create", deployment(name, 1));
  const { traceId = "" } = await recording(request);
  expect(traceId).not.toBe("");
  await page.goto("/traces");
  const dialog = await confirmAll(page, name, 1);
  await expect(dialog.getByRole("region", { name: "残すもの" })).toContainText("記録の途中か");
  await expect(dialog.getByRole("button", { name: "消せるトレースはありません" })).toBeDisabled();
  await dialog.getByRole("button", { name: "消さない" }).click();

  await waitIdle(request);
  await page.reload();
  const again = await confirmAll(page, name, 1);
  await again.getByRole("button", { name: "1 件を消す" }).click();
  await expect(again.getByRole("status")).toContainText("1 件のトレースを消しました。");
  expect((await traces(request)).map((t) => t.id)).not.toContain(traceId);
  expect(errors).toEqual([]);
});
