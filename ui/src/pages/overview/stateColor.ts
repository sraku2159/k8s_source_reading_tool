/**
 * コンポーネントの状態ごとの色（Mantine の色の名前）。全体図の枠とバッジ、コンポーネントのページのバッジで同じ色を使う。
 * 停止と知らない状態は灰色にする。
 */
const stateColors: Record<string, string> = {
  building: "yellow",
  initializing: "blue",
  running: "green",
  "shutting-down": "grape",
  failed: "red",
};

/** state の色の名前を返す。状態を取得中（undefined）、停止、知らない状態は gray。 */
export function stateColor(state: string | undefined): string {
  return stateColors[state ?? ""] ?? "gray";
}
