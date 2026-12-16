// データの送信のページ（ui/src/pages/submit）を操作する部品。種類を選ぶ、YAML のエディタ（Monaco）とフォームで編集する、
// 操作を選んで送る。
import { expect, type Locator, type Page } from "@playwright/test";
import { parse } from "yaml";
import { kubectl } from "./kubectl";
import { recordingTimeoutMs } from "./trace";

/** YAML のエディタ。 */
export const yamlEditor = (page: Page) => page.getByRole("group", { name: "マニフェスト" });

/** YAML のエディタに今出ている行（Monaco は空白を nbsp で描くので、正規表現の \s で比べる）。 */
export const editorLines = (page: Page) => yamlEditor(page).locator(".view-lines");

/** フォーム。 */
export const manifestForm = (page: Page) => page.getByRole("region", { name: "フォーム" });

/** フォームの、path（例: spec.replicas）の値を入れる入力。 */
export const formField = (page: Page, path: string) => manifestForm(page).getByLabel(path, { exact: true });

/**
 * フォームの、path の入力を囲むラベル。ラベルの title がフィールドの説明。has の locator は絞り込む要素（label）の
 * 中から探すので、フォームから始めずにページから作る。
 */
export const formFieldLabel = (page: Page, path: string) =>
  manifestForm(page).locator("label", { has: page.getByLabel(path, { exact: true }) });

/** エディタの中の、ちょうど text の字句（YAML のキーなど）。ui/e2e/tests/submit.e2e.ts と同じ見つけ方。 */
export const editorToken = (page: Page, text: string) =>
  yamlEditor(page)
    .locator(".view-line span span")
    .filter({ hasText: new RegExp(`^\\s*${text}$`) });

/**
 * 出ているホバー。Monaco はホバーの要素を2つ持ち、出ていないものには hidden を付ける（ui/e2e/tests/submit.e2e.ts）。
 */
export const shownHover = (page: Page) => page.locator(".monaco-hover:not(.hidden)");

/** 送信の結果。 */
export const submitResult = (page: Page) => page.getByRole("region", { name: "送信の結果" });

/** 送信のページを開き、種類 kindLabel（例: apps/v1 Deployment）を選んで、テンプレートがエディタとフォームに入るまで待つ。 */
export async function openKind(page: Page, kindLabel: string): Promise<void> {
  await page.goto("/submit");
  await page.getByLabel("種類").selectOption({ label: kindLabel });
  await expect(yamlEditor(page).locator(".monaco-editor")).toBeVisible();
  await expect(editorLines(page)).toContainText("metadata");
  await expect(formField(page, "metadata.name")).toBeVisible();
}

/**
 * エディタの、pattern に合う1行を text に置き換える。行の終わりから行の字下げの後ろまでを選んで打つので、字下げは残る。
 * 複数行を一度に打つと Monaco の自動の字下げが効くので、1行ずつ置き換える。
 */
export async function replaceEditorLine(page: Page, pattern: RegExp, text: string): Promise<void> {
  await yamlEditor(page).locator(".view-line").filter({ hasText: pattern }).first().click();
  await page.keyboard.press("End");
  await page.keyboard.press("Shift+Home");
  await page.keyboard.insertText(text);
  // 補完の一覧が出ていれば閉じる（あとで Enter を押しても補完を選ばないように）。
  await page.keyboard.press("Escape");
}

/**
 * 選べる操作の名前と、送ったあとの結果の見出し。画面（ui/src/pages/submit/submit.ts の operations）と同じ文を、
 * 画面のコードを読まずにここに書く（画面の文が変わったらシナリオで気づけるように）。
 */
const doneHeadings = {
  作成: "作成しました",
  更新: "更新しました",
  削除: "削除しました",
  patch: "patch を送りました",
  apply: "apply を送りました",
} as const;

/** 選べる操作の名前（ラジオボタンの名前）。 */
export type OperationLabel = keyof typeof doneHeadings;

/** 操作（作成、更新、削除、patch、apply）を選ぶ。 */
export async function chooseOperation(page: Page, label: OperationLabel): Promise<void> {
  await page.getByRole("radio", { name: label, exact: true }).check();
}

/**
 * 送信ボタンを押し、結果の見出し（例: 作成しました、patch を送りました）が出るまで待つ。記録の途中は送信ボタンが押せないので、
 * 押せるようになるまで待つ。
 */
export async function pressSubmit(page: Page, operationLabel: OperationLabel): Promise<Locator> {
  const button = page.getByRole("button", { name: "送信", exact: true });
  await expect(button).toBeEnabled({ timeout: recordingTimeoutMs });
  await button.click();
  const result = submitResult(page);
  await expect(result.getByRole("heading", { name: doneHeadings[operationLabel] })).toBeVisible();
  return result;
}

/** replicas の数を変える（scale）フォーム。エディタのマニフェストの名前と namespace に、spec.replicas だけを patch で送る。 */
export const scaleForm = (page: Page) => page.getByRole("form", { name: "replicas の数を変える" });

/**
 * scale フォームに replicas を入れて「scale」を押し、結果の見出し（patch を送りました）が出るまで待つ。記録の途中は
 * 押せないので、押せるようになるまで待つ。
 */
export async function pressScale(page: Page, replicas: number): Promise<Locator> {
  const form = scaleForm(page);
  await form.getByLabel("replicas", { exact: true }).fill(String(replicas));
  const button = form.getByRole("button", { name: "scale", exact: true });
  await expect(button).toBeEnabled({ timeout: recordingTimeoutMs });
  await button.click();
  const result = submitResult(page);
  await expect(result.getByRole("heading", { name: doneHeadings.patch })).toBeVisible();
  return result;
}

/** 送信の結果の、項目 term（例: resourceVersion）の値。 */
export async function resultValue(result: Locator, term: string): Promise<string> {
  const dd = result.locator("dt", { hasText: new RegExp(`^${term}$`) }).locator("xpath=following-sibling::dd[1]");
  return (await dd.textContent()) ?? "";
}

/** kubectl get -o yaml でオブジェクトを読み、読んだ YAML をオブジェクトにして返す。 */
export function getObject(resource: string, name: string, namespace = "default"): Record<string, unknown> {
  return parse(kubectl(["get", resource, name, "-n", namespace, "-o", "yaml"])) as Record<string, unknown>;
}

/** オブジェクトがまだあるか（kubectl get --ignore-not-found の出力が空でないか）。 */
export function objectExists(resource: string, name: string, namespace = "default"): boolean {
  return kubectl(["get", resource, name, "-n", namespace, "--ignore-not-found", "-o", "name"]).trim() !== "";
}

/**
 * 作った Deployment を消す（後片付け）。kubelet がないので Pod は Terminating のまま残りうるが、待たない。
 * 記録の途中に消すとその記録に入るので、waitIdle のあとに呼ぶ。
 */
export function deleteDeployments(names: readonly string[]): void {
  if (names.length > 0) {
    kubectl(["delete", "deployment", "-n", "default", "--ignore-not-found", "--wait=false", ...names]);
  }
}
