import type { ColorRole } from "../../ui/tokens";

/**
 * コンポーネントの状態ごとの色の役割（ui/tokens.ts）。全体図の枠とバッジ、コンポーネントのページのバッジで同じ色を使う。
 * 停止と知らない状態は目立たせない色（neutral）にする。
 */
const stateColors: Readonly<Record<string, ColorRole>> = {
  building: "progress",
  initializing: "info",
  running: "success",
  "shutting-down": "stopping",
  failed: "danger",
};

/** state の色の役割を返す。状態を取得中（undefined）、停止、知らない状態は neutral。 */
export function stateColor(state: string | undefined): ColorRole {
  return stateColors[state ?? ""] ?? "neutral";
}
