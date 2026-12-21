import type { Step } from "../../gen/trace/v1/trace_pb";
import type { Trace } from "../../gen/ui/v1/ui_pb";
import { shortFunction } from "../trace/stepFlow";
import { unrelatedIds } from "../trace/traceView";

/**
 * トレースから下書きしたサブゴール1つ（docs/decisions/0023-goal-driven-reading.md の 1）。title は受け渡しのコンポーネント
 * （例: 「kube-apiserver → etcd」）、description は範囲の最初のステップの説明。from と to は範囲の両端のステップの ID で、
 * トレースのステップの並びで from から to まで（両端を含む）。
 */
export interface SubgoalDraft {
  title: string;
  description: string;
  from: string;
  to: string;
}

/** ステップの観測する箇所の定義に書いた説明を返す。定義がないか説明がなければ空にする。 */
export type DescribeStep = (step: Step) => string;

/**
 * 1つのコンポーネントの中で続いたステップのかたまり。entry は、ほかのコンポーネントから関連付けでこのかたまりに入った
 * ときの、そのコンポーネント。トレースの最初のかたまりなど、入ってきた関連付けがなければ undefined。
 */
interface Chunk {
  entry?: string;
  component: string;
  steps: Step[];
}

/** かたまりを1つ以上まとめたもの。1つの下書きになる。keys は、まとめたかたまりの受け渡し（entry → component）。 */
interface Group {
  chunks: Chunk[];
  keys: Set<string>;
}

/**
 * 同じ受け渡しがこの数のまとまりのうちにまた出てきたら、そのあいだをまとめる。1つの送信から作った複数のオブジェクト
 * （Deployment の Pod など）が、kube-apiserver と etcd を入り混じって行き来するときに、行き来ごとに下書きを作らないため。
 */
const loopWindow = 3;

const keyOf = (c: Chunk) => `${c.entry ?? ""}\u0000${c.component}`;

/**
 * トレースからサブゴールを下書きする（0023 の 1 の「下書きの作り方」）。
 * 1. 0016 の「関係する処理だけ」で絞ったステップ（捨てたイベントの知らせを除く）を、記録した順に見る。
 * 2. ほかのコンポーネントのステップから関連付け（Link）が入ってくるステップで区切り、かたまりにする。
 * 3. 同じ受け渡しが loopWindow のうちにまた出たら、そのあいだのかたまりを1つにまとめる。
 * 4. まとまりごとに1つの下書きにする。見出しは、受け渡しの元のコンポーネントと、まとまりに出てくるコンポーネントを
 *    出てきた順に「 → 」でつなぐ。説明は、まとまりの最初のステップの説明で、なければ「コンポーネント: 関数名」。
 */
export function draftSubgoals(trace: Trace, describe: DescribeStep): SubgoalDraft[] {
  const unrelated = unrelatedIds(trace);
  const steps = trace.steps.filter((s) => s.lost === 0n && !unrelated.has(s.id));
  const kept = new Set(steps.map((s) => s.id));
  const componentOf = new Map(trace.steps.map((s) => [s.id, s.component]));
  const entries = new Map<string, string>();
  for (const link of trace.result?.links ?? []) {
    const from = componentOf.get(link.from);
    const to = componentOf.get(link.to);
    if (from !== undefined && from !== to && kept.has(link.from) && !entries.has(link.to)) {
      entries.set(link.to, from);
    }
  }
  const chunks: Chunk[] = [];
  for (const step of steps) {
    const entry = entries.get(step.id);
    const last = chunks.at(-1);
    if (last === undefined || entry !== undefined) {
      chunks.push({ entry, component: step.component, steps: [step] });
    } else {
      last.steps.push(step);
    }
  }
  return groupLoops(chunks).map((g) => toDraft(g, describe));
}

function groupLoops(chunks: readonly Chunk[]): Group[] {
  const groups: Group[] = [];
  for (const chunk of chunks) {
    const key = keyOf(chunk);
    const start = groups.length - loopWindow;
    const found = groups.findIndex((g, i) => i >= start && g.keys.has(key));
    if (found < 0) {
      groups.push({ chunks: [chunk], keys: new Set([key]) });
      continue;
    }
    const merged = groups.splice(found);
    groups.push({
      chunks: [...merged.flatMap((g) => g.chunks), chunk],
      keys: new Set([...merged.flatMap((g) => [...g.keys]), key]),
    });
  }
  return groups;
}

function toDraft(group: Group, describe: DescribeStep): SubgoalDraft {
  const [head] = group.chunks;
  const names = [head.entry, ...group.chunks.map((c) => c.component)].filter((n): n is string => n !== undefined);
  const first = head.steps[0];
  const last = group.chunks.at(-1)?.steps.at(-1) ?? first;
  return {
    title: [...new Set(names)].join(" → "),
    description: describe(first).trim() || `${first.component}: ${shortFunction(first.function)}`,
    from: first.id,
    to: last.id,
  };
}

/** トレースのステップの並びで、範囲 from〜to に stepId が入るか。範囲のステップがトレースにないときは入らない。 */
export function rangeContains(trace: Trace, range: { from: string; to: string }, stepId: string): boolean {
  const index = (id: string) => trace.steps.findIndex((s) => s.id === id);
  const [from, to, at] = [index(range.from), index(range.to), index(stepId)];
  return from >= 0 && to >= from && at >= from && at <= to;
}

/** 範囲を調整するときに選べるステップ1つ。order は、トレースのすべてのステップで振った番号（トレースのページと同じ）。 */
export interface RangeChoice {
  id: string;
  order: number;
  step: Step;
}

/**
 * 下書き index の範囲の始まりと終わりに選べるステップ。前の下書きの始まりから次の下書きの終わりまでの、関係する処理だけ
 * （下書きと同じ絞り方）を、トレースの並びで返す。前後の下書きがなければ、トレースの初めか終わりまで。
 */
export function rangeChoices(trace: Trace, drafts: readonly SubgoalDraft[], index: number): RangeChoice[] {
  const position = new Map(trace.steps.map((s, i) => [s.id, i]));
  const first = position.get(drafts[index - 1]?.from ?? "") ?? 0;
  const last = position.get(drafts[index + 1]?.to ?? "") ?? trace.steps.length - 1;
  const unrelated = unrelatedIds(trace);
  return trace.steps
    .map((step, i) => ({ id: step.id, order: i + 1, step }))
    .filter(
      ({ step, order }) => order - 1 >= first && order - 1 <= last && step.lost === 0n && !unrelated.has(step.id),
    );
}

/**
 * 下書き index の範囲を from〜to にした並び。from が to より後ろなら入れ替える（どちらを先に選んでも範囲になるように）。
 * ほかの下書きは変えない。
 */
export function moveRange(
  trace: Trace,
  drafts: readonly SubgoalDraft[],
  index: number,
  from: string,
  to: string,
): SubgoalDraft[] {
  const position = (id: string) => trace.steps.findIndex((s) => s.id === id);
  const [start, end] = position(from) <= position(to) ? [from, to] : [to, from];
  return drafts.map((d, i) => (i === index ? { ...d, from: start, to: end } : d));
}

/** 選べるトレースのうち、一番新しく送ったもの（初めから選んでおくトレース）。なければ undefined。 */
export function newestTrace<T extends { id: string; startedAt?: { seconds: bigint; nanos: number } }>(
  traces: readonly T[],
): T | undefined {
  const at = (t: T) => (t.startedAt?.seconds ?? 0n) * 1_000_000_000n + BigInt(t.startedAt?.nanos ?? 0);
  return traces.reduce<T | undefined>((best, t) => (best === undefined || at(t) > at(best) ? t : best), undefined);
}
