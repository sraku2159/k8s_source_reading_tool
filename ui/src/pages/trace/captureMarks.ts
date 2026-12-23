import type { CaptureDeletion, CaptureSkipMark } from "../../gen/trace/v1/trace_pb";
import { formatDateTime } from "../../api/timestamp";

/** スナップショットを取らなかった理由の表示（trace.v1.CaptureSkipMark の reason）。知らない値は、理由が分からないとする。 */
export function describeSkipReason(reason: string): string {
  switch (reason) {
    case "over-budget":
      return "ディスクの上限に達したため";
    case "busy":
      return "前のスナップショットを処理している途中だったため";
    case "failed":
      return "スナップショットを作れなかったため";
    default:
      return "理由は分かりません";
  }
}

/** 取らなかったマークを、コンポーネントと関数と理由ごとにまとめた1行。 */
export interface SkipGroup {
  component: string;
  function: string;
  reason: string;
  count: number;
}

/**
 * 取らなかったマークを、コンポーネントと関数と理由ごとに数える。並びは、それぞれの組が最初に出てきた順。
 * 上限に達したあとは入口に当たるたびにマークが増えるので、1つずつは並べない。
 */
export function groupSkips(skips: readonly CaptureSkipMark[]): SkipGroup[] {
  const groups = new Map<string, SkipGroup>();
  for (const s of skips) {
    const key = JSON.stringify([s.component, s.function, s.reason]);
    const g = groups.get(key);
    groups.set(
      key,
      g ? { ...g, count: g.count + 1 } : { component: s.component, function: s.function, reason: s.reason, count: 1 },
    );
  }
  return [...groups.values()];
}

/**
 * スナップショットごとの、消した記録（trace.v1.CaptureDeletion）。同じスナップショットの記録が2つ以上あれば、先に足した
 * ものを使う。
 */
export function deletionsByCapture(deletions: readonly CaptureDeletion[]): ReadonlyMap<string, CaptureDeletion> {
  const out = new Map<string, CaptureDeletion>();
  for (const d of deletions) {
    if (!out.has(d.capture)) {
      out.set(d.capture, d);
    }
  }
  return out;
}

/** 消したスナップショットの説明。理由（reason）の知らない値は、理由が分からないとする。 */
export function describeDeletion(d: CaptureDeletion): string {
  const when = formatDateTime(d.at);
  switch (d.reason) {
    case "space":
      return `置き場所の上限のため、${when} に消しました`;
    default:
      return `${when} に消しました（理由は分かりません）`;
  }
}
