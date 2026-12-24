import type { Step } from "../../gen/trace/v1/trace_pb";
import type { Trace } from "../../gen/ui/v1/ui_pb";
import { shortFunction } from "../../api/functionName";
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
 * ときの、そのコンポーネント。source は、その関連付けの元のステップが、そのコンポーネントの中で続いてきた元の
 * かたまりの番号（chunks の添え字）。
 * トレースの最初のかたまりなど、入ってきた関連付けがなければ、どちらも undefined。
 */
interface Chunk {
  entry?: string;
  source?: number;
  component: string;
  steps: Step[];
}

/**
 * かたまりを1つ以上まとめたもの。1つの下書きになる。roundTrips は kube-apiserver と etcd の往復が続く分をまとめた
 * もの（mergeRoundTrips）のときに true にする。
 */
interface Group {
  chunks: Chunk[];
  roundTrips?: boolean;
}

/**
 * 同じ受け渡しがこの数のまとまりのうちにまた出てきたら、そのあいだをまとめる候補にする。1つの送信から作った複数の
 * オブジェクト（Deployment の Pod など）が、kube-apiserver と etcd を入り混じって行き来するときに、行き来ごとに下書きを
 * 作らないため。まとめるのは同じ処理から分かれたかたまりどうしだけなので（groupLoops）、Pod の作成とスケジュールが
 * 少しずつずれて入り混じる場合も拾えるように、少し広めにとる。
 */
const loopWindow = 6;

const apiserver = "kube-apiserver";
const etcd = "etcd";
const storage = new Set([apiserver, etcd]);

/** 往復をまとめるのに要る、kube-apiserver から etcd への書き込みの数。1往復だけなら分けたままにする。 */
const minRoundTrips = 2;

const keyOf = (c: Chunk) => `${c.entry ?? ""}\u0000${c.component}`;

/**
 * トレースからサブゴールを下書きする（0023 の 1 の「下書きの作り方」）。
 * 1. 0016 の「関係する処理だけ」で絞ったステップ（捨てたイベントの知らせを除く）を、処理の流れの順に見る。
 * 2. ほかのコンポーネントのステップから関連付け（Link）が入ってくるステップで区切り、かたまりにする。
 * 3. 同じ受け渡しが loopWindow のうちにまた出て、2つのかたまりが同じ処理から分かれたもの（入ってきた関連付けの元が
 *    同じまとまりにある）なら、そのあいだのかたまりを1つにまとめる（groupLoops）。
 * 4. kube-apiserver と etcd のあいだの受け渡しだけのまとまりが続き、kube-apiserver から etcd への書き込みが
 *    minRoundTrips 回以上あれば、それらを1つにまとめる（mergeRoundTrips）。
 * 5. まとまりごとに1つの下書きにする。見出しは、受け渡しの元のコンポーネントと、まとまりに出てくるコンポーネントを
 *    出てきた順に「 → 」でつなぐ。説明は、まとまりの最初のステップの説明で、なければ「コンポーネント: 関数名」。
 */
export function draftSubgoals(trace: Trace, describe: DescribeStep): SubgoalDraft[] {
  const unrelated = unrelatedIds(trace);
  const steps = trace.steps.filter((s) => s.lost === 0n && !unrelated.has(s.id));
  const kept = new Set(steps.map((s) => s.id));
  const componentOf = new Map(trace.steps.map((s) => [s.id, s.component]));
  const entries = new Map<string, { component: string; from: string }>();
  const within = new Map<string, string>();
  for (const link of trace.result?.links ?? []) {
    const from = componentOf.get(link.from);
    const to = componentOf.get(link.to);
    if (from === undefined || !kept.has(link.from)) {
      continue;
    }
    if (from !== to && !entries.has(link.to)) {
      entries.set(link.to, { component: from, from: link.from });
    } else if (from === to && !within.has(link.to)) {
      within.set(link.to, link.from);
    }
  }
  const chunks: Chunk[] = [];
  // ステップが、そのコンポーネントの中でどのかたまりから続いた処理か（chunks の添え字）。かたまりは処理の流れの順に
  // 区切るので、同じコンポーネントの関連付けで続いたステップでも、あいだにほかのコンポーネントのステップが入ると
  // 別のかたまりに入る（ReplicaSet の同期のあとに記録した Pod の作成など）。そのときも、続いた元のかたまりを指す。
  const originOf = new Map<string, number>();
  for (const step of steps) {
    const entry = entries.get(step.id);
    const last = chunks.at(-1);
    if (last === undefined || entry !== undefined) {
      chunks.push({
        entry: entry?.component,
        source: entry && originOf.get(entry.from),
        component: step.component,
        steps: [step],
      });
    } else {
      last.steps.push(step);
    }
    const prev = entry === undefined ? within.get(step.id) : undefined;
    originOf.set(step.id, (prev === undefined ? undefined : originOf.get(prev)) ?? chunks.length - 1);
  }
  return mergeRoundTrips(groupLoops(chunks)).map((g) => toDraft(g, describe));
}

/**
 * かたまりを、同じ処理から分かれて入り混じった受け渡しごとにまとめる。かたまり c を、前のかたまり x のまとまりに
 * まとめるのは、次の3つがそろうときだけにする。
 * - x と c の受け渡し（entry → component）が同じ。
 * - x のまとまりが、後ろから loopWindow 個のまとまりに入っている。
 * - c の関連付けの元のかたまりが、x の関連付けの元と同じまとまりか、x と同じまとまりにある。たとえば ReplicaSet の
 *   同期の1つのかたまりから作った Pod の書き込みどうしは、元が同じまとまりにある。
 *
 * 3つめの条件がないと、まとめたまとまりがほかの受け渡しを呑み込むたびに、そのあとの行き来（kube-apiserver → etcd、
 * etcd → kube-apiserver など、どのトレースにも何度も出るもの）がまたそのまとまりに当たり、トレースのほぼ全体が1つの
 * 下書きにつながってしまう（#748）。
 */
function groupLoops(chunks: readonly Chunk[]): Group[] {
  const groups: number[][] = [];
  const groupOf: number[] = [];
  const siblingGroup = (i: number): number | undefined => {
    const chunk = chunks[i];
    if (chunk.source === undefined) {
      return undefined;
    }
    const sourceGroup = groupOf[chunk.source];
    const key = keyOf(chunk);
    for (let j = i - 1; j >= 0 && groupOf[j] >= groups.length - loopWindow; j--) {
      const other = chunks[j];
      const otherSource = other.source === undefined ? undefined : groupOf[other.source];
      if (keyOf(other) === key && (otherSource === sourceGroup || groupOf[j] === sourceGroup)) {
        return groupOf[j];
      }
    }
    return undefined;
  };
  for (const i of chunks.keys()) {
    const found = siblingGroup(i);
    const merged = found === undefined ? [i] : [...groups.splice(found).flat(), i];
    const at = groups.length;
    groups.push(merged);
    for (const c of merged) {
      groupOf[c] = at;
    }
  }
  return groups.map((g) => ({ chunks: g.map((c) => chunks[c]) }));
}

/**
 * まとまりの受け渡しがどれも kube-apiserver と etcd のあいだのものか。トレースの最初のかたまりを含むまとまりは、
 * 入ってきた受け渡しがないので当たらない。
 */
const isStorageOnly = (g: Group) =>
  g.chunks.every((c) => c.entry !== undefined && storage.has(c.entry) && storage.has(c.component));

const storageWrites = (groups: readonly Group[]) =>
  groups.flatMap((g) => g.chunks).filter((c) => c.entry === apiserver && c.component === etcd).length;

/**
 * kube-apiserver と etcd の往復が続く分を1つのまとまりにする。kube-apiserver と etcd のあいだの受け渡しだけの
 * まとまりが並ぶところで、kube-apiserver から etcd への書き込みが minRoundTrips 回以上あれば、並んだまとまりを
 * 1つにまとめる。ステータスの書き戻しなどで1往復ずつの下書きが何十件も並ぶと、読む単位として
 * 多すぎるため（#756）。ほかのコンポーネントの受け渡しをはさむ往復どうしはまとめない。
 */
function mergeRoundTrips(groups: readonly Group[]): Group[] {
  const runs: Group[][] = [];
  for (const group of groups) {
    const last = runs.at(-1);
    if (last !== undefined && isStorageOnly(group) && isStorageOnly(last[0])) {
      last.push(group);
    } else {
      runs.push([group]);
    }
  }
  return runs.flatMap((run) =>
    run.length > 1 && storageWrites(run) >= minRoundTrips
      ? [{ chunks: run.flatMap((g) => g.chunks), roundTrips: true }]
      : run,
  );
}

function toDraft(group: Group, describe: DescribeStep): SubgoalDraft {
  const [head] = group.chunks;
  const names = [head.entry, ...group.chunks.map((c) => c.component)].filter((n): n is string => n !== undefined);
  const first = head.steps[0];
  const last = group.chunks.at(-1)?.steps.at(-1) ?? first;
  return {
    title: group.roundTrips ? `${apiserver} ↔ ${etcd}` : [...new Set(names)].join(" → "),
    description: describe(first).trim() || `${first.component}: ${shortFunction(first.function)}`,
    from: first.id,
    to: last.id,
  };
}

/** トレースのステップの並びで、範囲 from〜to に stepId が入るか。範囲のステップがトレースにないときは入らない。 */
export function rangeContains(trace: Trace, range: { from: string; to: string }, stepId: string): boolean {
  const index = (id: string) => trace.steps.findIndex((s) => s.id === id);
  const [from, to, at] = [index(range.from), index(range.to), index(stepId)];
  return from >= 0 && to >= 0 && at >= Math.min(from, to) && at <= Math.max(from, to);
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
