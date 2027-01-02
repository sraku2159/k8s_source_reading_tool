// メモの一覧と、ゴールのページのメモ（docs/decisions/0043-notes.md）を、本物の kaidoku-dev で確かめる。
// どのテストも、自分で作ったゴールとメモだけを使い、終わったら消す。
import { expect, test, type APIRequestContext, type Page } from "@playwright/test";
import { call, cleanUpStep } from "./support/api";
import { GoalBox, openGoalPage } from "./support/goals";
import { collectErrors, testName } from "./support/page";
import { rpc } from "./support/rpc";

interface NoteJson {
  id: string;
  body: string;
  links?: { goal?: { goalId: string }; subgoal?: { goalId: string; subgoalId: string } }[];
}

const goals = new GoalBox();

const notesWith = async (request: APIRequestContext, text: string): Promise<NoteJson[]> =>
  ((await call<{ notes?: NoteJson[] }>(request, rpc("NoteService", "ListNotes"))).notes ?? []).filter((n) =>
    n.body.includes(text),
  );

/** このテストで書いたメモの目印。 */
let mark = "";

test.beforeEach(async ({ request }) => {
  mark = testName("note");
  await goals.start(request);
});

test.afterEach(async ({ request }) => {
  await cleanUpStep(async () => {
    for (const n of await notesWith(request, mark)) {
      await call(request, rpc("NoteService", "DeleteNote", { id: n.id }));
    }
  });
  await goals.finish(request);
});

const noteIn = (page: Page, text: string) => page.getByRole("listitem").filter({ hasText: text });

test("ゴールとサブゴールにメモを書き、直し、ゴールを消してもメモの一覧に残る", async ({ page, request }) => {
  const errors = collectErrors(page);
  const title = testName("with-notes");
  const id = await goals.create(request, { title, subgoals: [{ title: "保存する" }] });
  await openGoalPage(page, id);
  await page.getByRole("button", { name: "このゴールにメモを書く" }).click();
  await page.getByRole("textbox", { name: "このゴールに付けるメモ" }).fill(`# ${mark}\n\n- \`controller\` が増やす`);
  await page.getByRole("button", { name: "メモを保存する" }).click();
  const ofGoal = page.getByRole("list", { name: "このゴールのメモ" });
  await expect(ofGoal.locator("code")).toHaveText("controller");

  await page.getByRole("button", { name: "サブゴール 1 にメモを書く" }).click();
  await page.getByRole("textbox", { name: "サブゴール 1 に付けるメモ" }).fill(`${mark} etcd`);
  await page.getByRole("button", { name: "メモを保存する" }).click();
  const ofSubgoal = page.getByRole("list", { name: "サブゴール 1 のメモ" });
  await ofSubgoal.getByRole("button", { name: "直す" }).click();
  await page.getByRole("textbox", { name: "メモを直す" }).fill(`${mark} etcd に書く所`);
  await page.getByRole("button", { name: "メモを保存する" }).click();
  await expect(ofSubgoal).toContainText("etcd に書く所");

  // 開き直しても同じ所に出る。一覧からは、付いているゴールを開ける。
  await page.reload();
  await expect(ofGoal).toContainText(mark);
  await expect(ofSubgoal).toContainText("etcd に書く所");
  await page.goto("/notes");
  await page.getByRole("textbox", { name: "メモを探す" }).fill(`${mark} ${title}`);
  await expect(page.getByRole("list", { name: "メモ", exact: true }).getByRole("button", { name: "直す" })).toHaveCount(
    2,
  );
  await noteIn(page, "etcd に書く所").getByRole("link").click();
  await expect(page).toHaveURL(new RegExp(`/goals/${id}$`));

  await call(request, rpc("GoalService", "DeleteGoal", { id }));
  const left = await notesWith(request, mark);
  expect(left.map((n) => n.links ?? [])).toEqual([[], []]);
  expect(errors).toEqual([]);
});

test("どこにも付けないメモを書き、絞り込み、消す", async ({ page, request }) => {
  const errors = collectErrors(page);
  await page.goto("/notes");
  await page.getByRole("button", { name: "メモを書く" }).click();
  await page.getByRole("textbox", { name: "どこにも付けないメモ" }).fill(mark);
  await page.getByRole("button", { name: "メモを保存する" }).click();
  await expect(noteIn(page, mark)).toContainText("どこにも付いていません。");
  await page.getByText("トレースのステップ", { exact: true }).click();
  await expect(noteIn(page, mark)).toHaveCount(0);
  await page.getByText("付いていない", { exact: true }).click();
  await noteIn(page, mark).getByRole("button", { name: "消す", exact: true }).click();
  await page.getByRole("button", { name: "消してよい" }).click();
  await expect(noteIn(page, mark)).toHaveCount(0);
  expect(await notesWith(request, mark)).toEqual([]);
  expect(errors).toEqual([]);
});
