import { Code } from "@connectrpc/connect";
import { failureNotice, type FailureNotice, type FailureReasons } from "../../api/failure";

/** 関数の入口で取ったスナップショット id を開くページの URL。 */
export function captureUrl(id: string): string {
  return `/snapshots/captures/${encodeURIComponent(id)}`;
}

/** スナップショットの一覧のページの、関数の入口で取ったスナップショット id の行への URL。 */
export function captureListUrl(id: string): string {
  return `/snapshots#${captureAnchor(id)}`;
}

/** 関数の入口で取ったスナップショットの一覧の行の HTML の id。 */
export function captureAnchor(id: string): string {
  return `capture-${id}`;
}

/** 目録を読めず、取った関数、goroutine、止めた時間が分からないスナップショットか。分かるのは、ID、時刻、大きさ、コンポーネントだけ。 */
export function recordUnreadable(capture: { function: string }): boolean {
  return capture.function === "";
}

/** 目録を読めないスナップショット（recordUnreadable）の説明。 */
export const unreadableRecordNote = "目録を読めないので、取った関数、goroutine、止めた時間は分かりません。";

/** 開けないスナップショット（Capture.missing）の説明。 */
export const missingCaptureNote =
  "取ったときのバイナリが、コンポーネントをビルドし直したときに消えたので、開けません。いま取るスナップショットは、バイナリを一緒に残すので、ビルドし直しても開けます。";

/** 関数の入口で取ったスナップショットの操作のエラーの種類ごとの説明。 */
const codeDescriptions: FailureReasons = {
  [Code.FailedPrecondition]:
    "スナップショットを開けません。コンポーネントごとのコンテナを使って起動していないか、スナップショットを置いたコンテナが動いていません",
  [Code.NotFound]: "スナップショットが見つかりません。すでに消えているかもしれません",
};

/** 関数の入口で取ったスナップショットの操作 action（例: スタックの取得）に失敗したときの文。 */
export function describeCaptureError(action: string, err: unknown): FailureNotice {
  return failureNotice(action, err, codeDescriptions);
}

/**
 * 関数の入口で取ったスナップショットの一覧の見出しの下の説明。文を1つの文字列にするのは、JSX で文を行に分けて書くと、
 * 行の間に空白が入るため（「決めます。 スナップショット」のようになる）。forGoal なら、ゴールのページの説明を足す。
 */
export function captureListDescription(forGoal: boolean): string {
  return [
    "詳しく記録する関数を指定して記録すると、その関数の入口に当たったときに、コンポーネントのスナップショットを取ります。",
    "取る回数は関数ごとに決めます。",
    "スナップショットを置く場所はコンポーネントごとに上限があり、上限に近づくと、記録を始める前に、ゴールに結んでいない古いものから消えます（消えるものは、送信のページで送る前に出します）。",
    "ビルドし直したあとも開けるように、取ったときのバイナリも一緒に残し、上限に数えます。同じビルドのスナップショットは1つのバイナリを共有し、最後の1つを消すとバイナリも消えます。",
    forGoal ? "ここには、このゴールのトレースを記録したときに取ったものだけを出します。" : "",
  ].join("");
}
