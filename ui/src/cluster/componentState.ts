import type { ComponentState } from "../gen/ui/v1/ui_pb";

/** 全体図と詳細ページに出す状態の名前（domain.ComponentState の値ごと）。 */
const stateLabels: Record<string, string> = {
  stopped: "停止",
  building: "ビルド中",
  initializing: "初期化中",
  running: "起動中",
  "shutting-down": "シャットダウン中",
  failed: "失敗",
};

/** 状態の表示名を返す。知らない状態は値をそのまま返す（バックエンドが状態を足しても表示は崩さない）。 */
export function stateLabel(state: string): string {
  return state === "" ? "不明" : (stateLabels[state] ?? state);
}

/** list の中の component の状態を返す。なければ undefined。 */
export function findState(list: readonly ComponentState[], component: string): ComponentState | undefined {
  return list.find((s) => s.component === component);
}

/**
 * 状態の一覧に、届いた状態を1つ重ねた新しい一覧を返す。同じコンポーネントの状態は置き換え、
 * 届いた状態がそれより古ければ置き換えない（取り直しとイベントの届く順が入れ替わっても戻らないように）。
 * 知らないコンポーネントなら末尾に足す。
 */
export function applyState(list: readonly ComponentState[], next: ComponentState): ComponentState[] {
  const i = list.findIndex((s) => s.component === next.component);
  if (i < 0) {
    return [...list, next];
  }
  const current = list[i];
  if (isOlder(next, current)) {
    return [...list];
  }
  return list.map((s, j) => (j === i ? next : s));
}

function isOlder(a: ComponentState, b: ComponentState): boolean {
  if (!a.time || !b.time) {
    return false;
  }
  return a.time.seconds < b.time.seconds || (a.time.seconds === b.time.seconds && a.time.nanos < b.time.nanos);
}
