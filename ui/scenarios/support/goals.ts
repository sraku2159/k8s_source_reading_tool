// ゴールのページ（ui/src/pages/GoalPage.tsx）のシナリオの部品。前からあるゴールは変えず、試すゴールを新しく作り、終わったら消す。
// ゴールを画面で開くと、ブレークポイントと観測する箇所がそのゴールのものに替わるので、始める前に開いていたゴールを覚えておき、
// 終わったら開き直す。
import { expect, type APIRequestContext, type Page } from "@playwright/test";
import { call, type TraceSummary } from "./api";
import { deployment } from "./manifests";
import { tryCall, waitNoRecording } from "./detail";
import { testName } from "./page";
import { waitForTraceOf } from "./trace";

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
  const res = await call<{ goal?: GoalJson }>(request, "GoalService", "GetGoal", { id });
  expect(res.goal, `ゴール ${id} の応答が空`).toBeDefined();
  return res.goal as GoalJson;
}

/** 今のゴールの ID。開いていなければ undefined。 */
export async function currentGoalId(request: APIRequestContext): Promise<string | undefined> {
  return (await call<{ goal?: GoalJson }>(request, "GoalService", "GetCurrentGoal")).goal?.id;
}

/** 画面の URL（/goals/<id>）から、開いているゴールの ID を読む。 */
export async function goalIdFromUrl(page: Page): Promise<string> {
  await expect(page).toHaveURL(/\/goals\/[^/?#]+/);
  return decodeURIComponent(/\/goals\/([^/?#]+)/.exec(page.url())?.[1] ?? "");
}

/** ゴールのページを開き、中身の欄が出るまで待つ。 */
export async function openGoalPage(page: Page, id: string, query = ""): Promise<void> {
  await page.goto(`/goals/${encodeURIComponent(id)}${query}`);
  await expect(goalForm(page)).toBeVisible();
}

/** ゴールの文、YAML、メモ、サブゴールの欄。 */
export const goalForm = (page: Page) => page.getByRole("form", { name: "ゴールの中身" });

/** 「保存する」を押し、保存し終わるまで待つ。 */
export async function saveGoal(page: Page): Promise<void> {
  await goalForm(page).getByRole("button", { name: "保存する", exact: true }).click();
  await expect(goalForm(page).getByText("保存しました", { exact: true })).toBeVisible();
}

/**
 * 1つのシナリオのファイルが作るゴールの置き場。start を各テストの前に、finish をあとに呼ぶ。
 */
export class GoalBox {
  private created = new Set<string>();
  private before: string | undefined;

  /**
   * 今のゴールを覚える。どのゴールにも残していないブレークポイントや観測する箇所の変更があれば、試すと外れてしまうので失敗に
   * する。
   */
  async start(request: APIRequestContext): Promise<void> {
    this.before = await currentGoalId(request);
    if (this.before === undefined) {
      const placed = await call<{ breakpoints?: { id: string }[] }>(request, "BreakpointService", "ListBreakpoints");
      expect(
        [...(await unsavedProbeChanges(request)), ...(placed.breakpoints ?? []).map((b) => `ブレークポイント ${b.id}`)],
        "どのゴールにも残していない変更があります。シナリオで外してしまうので、先に元に戻すか、ゴールを開いて残してください",
      ).toEqual([]);
    }
  }

  /** 画面で作ったゴールを、終わったら消すものに入れる。 */
  own(id: string): string {
    this.created.add(id);
    return id;
  }

  /** ゴールを API で作る。 */
  async create(request: APIRequestContext, goal: Partial<GoalJson> & { title: string }): Promise<string> {
    const { id } = await call<{ id: string }>(request, "GoalService", "CreateGoal", { goal });
    return this.own(id);
  }

  /** 作ったゴールを消し（結んだトレースは残る）、始める前のゴールを開き直す。 */
  async finish(request: APIRequestContext): Promise<void> {
    const current = await currentGoalId(request);
    if (this.before !== undefined) {
      if (current !== this.before) {
        await call(request, "GoalService", "OpenGoal", { id: this.before, discardUnsavedProbes: true });
      }
    } else if (current !== undefined && this.created.has(current)) {
      // 前に開いていたゴールがないので、ブレークポイントも観測する箇所の変更もない空のゴールを開いてから消す。
      const empty = await this.create(request, { title: testName("empty") });
      await call(request, "GoalService", "OpenGoal", { id: empty, discardUnsavedProbes: true });
    }
    for (const id of this.created) {
      await tryCall(request, "GoalService", "DeleteGoal", { id });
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
      "ProbeService",
      "ListProbes",
      { component },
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
  await call(request, "ObjectService", "SubmitObject", {
    operation: "create",
    manifest: deployment(name, replicas),
    goalId,
  });
  return waitForTraceOf(request, name, "OPERATION_CREATE");
}
