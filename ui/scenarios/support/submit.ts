// データの送信のページ（ui/src/pages/submit）を操作する部品。種類を選ぶ、YAML のエディタ（Monaco）とフォームで編集する、
// 操作を選んで送る。ページは「YAML を書く」「記録のしかたを選ぶ」「送る」の3つの手順に分かれ、一度に1つだけ出る（#710）。
// 種類、エディタ、フォームは YAML を書く手順に、操作、送信のボタン、scale、送信の結果は送る手順にある。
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

/** 記録のしかたの名前（ラジオボタンの名前）。画面（ui/src/pages/submit/steps.ts の recordingModes）と同じ文。 */
export type RecordingModeLabel = "送って記録する" | "追跡のオーバーヘッドを測る";

/** 送る手順に出るもの。記録のしかたが「送って記録する」なら送信のフォーム、「追跡のオーバーヘッドを測る」なら測定のフォーム。 */
const sendStepForm = (page: Page, mode: RecordingModeLabel) =>
  page.getByRole("form", { name: mode === "送って記録する" ? "送信" : "追跡のオーバーヘッドを測る" });

/** 手順の切り替えのボタン（「次へ」か「戻る」）。手順の中身の下に1つずつ出る。 */
const stepButton = (page: Page, label: "次へ" | "戻る") => page.getByRole("button", { name: label, exact: true });

/**
 * YAML を書く手順から、記録のしかたで mode を選び、送る手順へ進む。もう送る手順にいて、mode のフォームが出ていれば
 * 何もしない。記録のしかたを選ぶ手順は、送る手順から「戻る」を1回押したところにある。
 */
export async function openSendStep(page: Page, mode: RecordingModeLabel = "送って記録する"): Promise<void> {
  const form = sendStepForm(page, mode);
  if (await form.isVisible()) {
    return;
  }
  const radio = page.getByRole("radio", { name: mode, exact: true });
  if (!(await radio.isVisible())) {
    // YAML を書く手順にいるか、送る手順で別の記録のしかたのフォームが出ている。
    await stepButton(page, (await yamlEditor(page).isVisible()) ? "次へ" : "戻る").click();
  }
  await radio.check();
  await stepButton(page, "次へ").click();
  await expect(form).toBeVisible();
}

/**
 * 送る手順か記録のしかたを選ぶ手順から、「戻る」を押して YAML を書く手順に戻る。送る手順からは2回押す。エディタが出るまで
 * 待つ。
 */
export async function openYamlStep(page: Page): Promise<void> {
  for (let i = 0; i < 2 && !(await yamlEditor(page).isVisible()); i++) {
    await stepButton(page, "戻る").click();
  }
  await expect(yamlEditor(page).locator(".monaco-editor")).toBeVisible();
}

/** 送信のページの、種類の一覧を開くボタン。名前は「種類」と、今選んでいる種類（例: 種類 apps/v1 Deployment）。 */
export const kindButton = (page: Page) => page.getByRole("button", { name: /^種類 / });

/** 文字を正規表現に入れるため、特別な意味を持つ文字をエスケープする。 */
const escapeRegExp = (text: string) => text.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");

/**
 * button を押して、説明を読みながら選ぶ一覧（ui/src/ui/DescribedPicker.tsx）を開く。searchLabel は、一覧の名前。
 */
async function openPicker(page: Page, button: Locator, searchLabel: string): Promise<Locator> {
  await button.click();
  const list = page.getByRole("listbox", { name: searchLabel });
  await expect(list).toBeVisible();
  return list;
}

/** 開いた一覧から、名前が label のものを選び、一覧が閉じるまで待つ。 */
async function chooseFrom(list: Locator, label: string): Promise<void> {
  await list.getByRole("option", { name: label, exact: true }).click();
  await expect(list).toHaveCount(0);
}

/** 送信のページの、種類の一覧を開く。 */
export const openKindList = (page: Page) => openPicker(page, kindButton(page), "種類を探す");

/** フォームの、path（例: spec。一番上は「一番上」）に足すフィールドの一覧を開く。 */
export const openFieldList = (page: Page, path: string) =>
  openPicker(
    page,
    manifestForm(page).getByRole("button", { name: new RegExp(`^${escapeRegExp(path)} にフィールドを足す`) }),
    "足すフィールドを探す",
  );

/** フォームの path に、フィールド name を足す。 */
export async function addField(page: Page, path: string, name: string): Promise<void> {
  await chooseFrom(await openFieldList(page, path), name);
}

/** 送信のページを開き、種類 kindLabel（例: apps/v1 Deployment）を選んで、テンプレートがエディタとフォームに入るまで待つ。 */
export async function openKind(page: Page, kindLabel: string): Promise<void> {
  await page.goto("/submit");
  await chooseFrom(await openKindList(page), kindLabel);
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

/** 送る手順へ進み、操作（作成、更新、削除、patch、apply）を選ぶ。 */
export async function chooseOperation(page: Page, label: OperationLabel): Promise<void> {
  await openSendStep(page);
  await page.getByRole("radio", { name: label, exact: true }).check();
}

/**
 * 送る手順へ進んで送信ボタンを押し、結果の見出し（例: 作成しました、patch を送りました）が出るまで待つ。記録の途中は
 * 送信ボタンが押せないので、押せるようになるまで待つ。
 */
export async function pressSubmit(page: Page, operationLabel: OperationLabel): Promise<Locator> {
  await openSendStep(page);
  const button = sendStepForm(page, "送って記録する").getByRole("button", { name: "送信", exact: true });
  await expect(button).toBeEnabled({ timeout: recordingTimeoutMs });
  await button.click();
  const result = submitResult(page);
  await expect(result.getByRole("heading", { name: doneHeadings[operationLabel] })).toBeVisible();
  return result;
}

/** replicas の数を変える（scale）フォーム。エディタのマニフェストの名前と namespace に、spec.replicas だけを patch で送る。 */
const scaleForm = (page: Page) => page.getByRole("form", { name: "replicas の数を変える" });

/**
 * 送る手順へ進み、scale フォームに replicas を入れて「scale」を押し、結果の見出し（patch を送りました）が出るまで待つ。
 * 記録の途中は押せないので、押せるようになるまで待つ。
 */
export async function pressScale(page: Page, replicas: number): Promise<Locator> {
  await openSendStep(page);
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
