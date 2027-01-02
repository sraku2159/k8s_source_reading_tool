// ゴールのページ（ui/src/pages/GoalPage.tsx）のシナリオの部品。前からあるゴールは変えず、試すゴールを新しく作り、終わったら消す。
// 「このゴールで読む」を押すと、ブレークポイントと観測する箇所がそのゴールのものに替わるので、始める前に読んでいたゴールを
// 覚えておき、終わったら戻す。
import { expect, type APIRequestContext, type Page } from "@playwright/test";
import { call, cleanUp, cleanUpStep, type TraceSummary } from "./api";
import { deployment } from "./manifests";
import { waitNoRecording } from "./detail";
import { waitForTraceOf } from "./trace";
import { rpc, type RequestOf } from "./rpc";

/** サブゴールが持つステップの範囲（GoalStepRange の JSON）。 */
export interface StepRangeJson {
  trace: string;
  from: string;
  to: string;
  stepIds?: string[];
}

export interface SubgoalJson {
  title: string;
  done?: boolean;
  note?: string;
  steps?: StepRangeJson;
}

export interface BreakpointPlaceJson {
  component: string;
  location: { file?: string; line?: string; function?: string };
}

/** ゴール（kaidoku.ui.v1.Goal の JSON のうち使う所）。 */
export interface GoalJson {
  closed?: boolean;
  conclusion?: string;
  id: string;
  title: string;
  object?: string;
  note?: string;
  subgoals?: SubgoalJson[];
  traces?: string[];
  snapshots?: string[];
  breakpoints?: BreakpointPlaceJson[];
}

/** ゴールを読む。 */
export async function getGoal(request: APIRequestContext, id: string): Promise<GoalJson> {
  const res = await call<{ goal?: GoalJson }>(request, rpc("GoalService", "GetGoal", { id }));
  expect(res.goal, `ゴール ${id} の応答が空`).toBeDefined();
  return res.goal as GoalJson;
}

/** 読んでいるゴール（バックエンドの今のゴール）の ID。なければ undefined。 */
export async function currentGoalId(request: APIRequestContext): Promise<string | undefined> {
  return (await call<{ goal?: GoalJson }>(request, rpc("GoalService", "GetCurrentGoal"))).goal?.id;
}

/** 画面の URL（/goals/<id>）から、開いているゴールの ID を読む。 */
export async function goalIdFromUrl(page: Page): Promise<string> {
  await expect(page).toHaveURL(/\/goals\/[^/?#]+/);
  return decodeURIComponent(/\/goals\/([^/?#]+)/.exec(page.url())?.[1] ?? "");
}

/** ゴールのページを開き、data ワードが出るまで待つ。 */
export async function openGoalPage(page: Page, id: string, query = ""): Promise<void> {
  await page.goto(`/goals/${encodeURIComponent(id)}${query}`);
  await expect(goalForm(page)).toBeVisible();
}

/** ゴールのページの「このゴールで読む」。読んでいるゴールのページには出ない。 */
export const readButton = (page: Page) => page.getByRole("button", { name: "このゴールで読む", exact: true });

/** 画面の上に、どのページでも出る、読んでいるゴールの名前と「やめる」。 */
export const readingBar = (page: Page) => page.getByRole("group", { name: "読んでいるゴール", exact: true });

/** ゴールのページを開いて「このゴールで読む」を押し、ブレークポイントと観測する箇所がこのゴールのものに替わるまで待つ。 */
export async function readGoal(page: Page, id: string, query = ""): Promise<void> {
  await openGoalPage(page, id, query);
  await readButton(page).click();
  await expect(page.getByText("このゴールを読んでいます", { exact: true })).toBeVisible();
}

/** ゴールの文、YAML、メモ、サブゴールの入力フォーム。 */
export const goalForm = (page: Page) => page.getByRole("form", { name: "ゴールの中身" });

/** 「保存する」を押し、保存し終わるまで待つ。 */
export async function saveGoal(page: Page): Promise<void> {
  await goalForm(page).getByRole("button", { name: "保存する", exact: true }).click();
  await expect(goalForm(page).getByText("保存しました", { exact: true })).toBeVisible();
}

/**
 * 1つのシナリオのファイルが作るゴールの保存先。start を各テストの前に、finish をあとに呼ぶ。
 */
export class GoalBox {
  private created = new Set<string>();
  private before: string | undefined;

  /**
   * 読んでいるゴールを覚える。どのゴールにも残していないブレークポイントや観測する箇所の変更があれば、試すと外れてしまうので失敗に
   * する。
   */
  async start(request: APIRequestContext): Promise<void> {
    this.before = await currentGoalId(request);
    if (this.before === undefined) {
      const placed = await call<{ breakpoints?: { id: string }[] }>(
        request,
        rpc("BreakpointService", "ListBreakpoints"),
      );
      expect(
        [...(await unsavedProbeChanges(request)), ...(placed.breakpoints ?? []).map((b) => `ブレークポイント ${b.id}`)],
        "どのゴールにも残していない変更があります。シナリオで外してしまうので、先に元に戻すか、「このゴールで読む」を押したゴールで置き直してください",
      ).toEqual([]);
    }
  }

  /** 画面で作ったゴールを、終わったら消すものに入れる。 */
  own(id: string): string {
    this.created.add(id);
    return id;
  }

  /** ゴールを API で作る。 */
  async create(
    request: APIRequestContext,
    goal: NonNullable<RequestOf<"GoalService", "CreateGoal">["goal"]>,
  ): Promise<string> {
    const { id } = await call<{ id: string }>(request, rpc("GoalService", "CreateGoal", { goal }));
    return this.own(id);
  }

  /** 作ったゴールを消し（結んだトレースは残る）、始める前に読んでいたゴールに戻す。 */
  async finish(request: APIRequestContext): Promise<void> {
    await cleanUpStep(async () => {
      const current = await currentGoalId(request);
      if (this.before !== undefined) {
        if (current !== this.before) {
          await call(request, rpc("GoalService", "OpenGoal", { id: this.before, discardUnsavedProbes: true }));
        }
      } else if (current !== undefined && this.created.has(current)) {
        await call(request, rpc("GoalService", "LeaveGoal"));
      }
    });
    for (const id of this.created) {
      await cleanUp(request, rpc("GoalService", "DeleteGoal", { id }));
    }
    this.created.clear();
  }
}

const probeComponents = ["etcd", "kube-apiserver", "kube-controller-manager", "kube-scheduler"];

/** 組み込みから変えている観測する箇所（足した定義と、外した組み込み）。 */
export async function unsavedProbeChanges(request: APIRequestContext): Promise<string[]> {
  const changed: string[] = [];
  for (const component of probeComponents) {
    const res = await call<{ probes?: { definition?: { id?: string }; added?: boolean; removed?: boolean }[] }>(
      request,
      rpc("ProbeService", "ListProbes", { component }),
    );
    for (const p of res.probes ?? []) {
      if (p.added || p.removed) {
        changed.push(`${component} ${p.definition?.id ?? ""}`);
      }
    }
  }
  return changed;
}

/** ゴール id を添えて Deployment を送り（API）、そのトレースの記録が終わるまで待つ。 */
export async function submitForGoal(
  request: APIRequestContext,
  goalId: string,
  name: string,
  replicas = 1,
): Promise<TraceSummary> {
  await waitNoRecording(request);
  await call(
    request,
    rpc("ObjectService", "SubmitObject", {
      operation: "create",
      manifest: deployment(name, replicas),
      goalId,
    }),
  );
  return waitForTraceOf(request, name, "OPERATION_CREATE");
}
