import type { Timestamp } from "@bufbuild/protobuf/wkt";
import type { Header, MissingValue, Result, Step, UnplacedProbe } from "../../gen/trace/v1/trace_pb";
import { absentGoroutineField } from "../features/features";
import { unplacedReasonFromName, unplacedReasonSentence } from "../probes/probes";
import { formatClock } from "../../api/timestamp";
import { toNanos } from "./traceView";

/** トレースのページに出す、1つのコンポーネントの観測しなかった定義。 */
export interface UnplacedGroup {
  component: string;
  items: UnplacedItem[];
  /** 記録の終わりまでトレーサーが外していた定義があるか。式や位置のエラーなので、定義を直せば次の記録から観測できる。 */
  fixable: boolean;
}

/** 観測しなかった1つの定義の、ID・観測するはずだった位置・理由の文。 */
export interface UnplacedItem {
  id: string;
  where: string;
  reason: string;
  /** トレーサーが返した元のエラーの文。なければ空。 */
  detail: string;
}

/** トレースの観測しなかった定義。 */
export interface UnplacedGroups {
  /** 記録の終わりまで観測しなかったか、途中で使わなくなった定義。 */
  unobserved: UnplacedGroup[];
  /** 記録の途中から観測した定義。 */
  observedLater: UnplacedGroup[];
}

/** 定義が観測したかを確かめるのに要る、ステップの項目。 */
export type ObservedStep = Pick<Step, "component" | "probe" | "time">;

/** トレーサーが定義を外したことを表す理由（domain.UnplacedRejected）。 */
const rejectedReason = "rejected";

/**
 * 観測しなかった定義（#786）を、コンポーネントの名前の順に並べる。result.unplaced は、記録を始めたあとに変わったコンポーネントの
 * 移り変わりで、途中で観測を始めた時刻（until）を持つ。until を足す前に記録したトレースは、最後の状態だけを持つので、見出しと
 * 比べて、途中で変わったことを書く。steps はトレースのすべてのステップで、途中で外した定義が、その前に観測していたかを確かめるのに
 * 使う（足した時点で誤っていた定義には、その前の観測がない）。
 */
export function unplacedGroups(
  header: Header | undefined,
  result: Result | undefined,
  steps: readonly ObservedStep[],
): UnplacedGroups {
  const atStart = header?.unplaced ?? {};
  const later = result?.unplaced ?? {};
  const components = [...new Set([...Object.keys(atStart), ...Object.keys(later)])].sort((a, b) => a.localeCompare(b));
  const groups = components.map((component) => {
    const before = atStart[component]?.probes ?? [];
    const after = later[component]?.probes ?? before;
    const has = (probes: readonly UnplacedProbe[], id: string) => probes.some((p) => p.id === id);
    const observed = steps.filter((s) => s.component === component);
    return {
      component,
      unobserved: [
        ...before.filter((p) => !has(after, p.id)).map((p) => unplacedItem(p, endedNote)),
        ...after
          .filter((p) => !observedLater(p))
          .map((p) =>
            unplacedItem(
              p,
              p.since || p.until || has(before, p.id) ? periodNote(p, observed) : startedNote(p, observed),
            ),
          ),
      ],
      observedLater: after.filter(observedLater).map((p) => unplacedItem(p, periodNote(p, observed))),
      fixable: after.some((p) => p.reason === rejectedReason && !p.until),
    };
  });
  return {
    unobserved: groups
      .map(({ component, unobserved, fixable }) => ({ component, items: unobserved, fixable }))
      .filter((g) => g.items.length > 0),
    observedLater: groups
      .map(({ component, observedLater }) => ({ component, items: observedLater, fixable: false }))
      .filter((g) => g.items.length > 0),
  };
}

/** 記録の途中から観測したか。 */
const observedLater = (p: UnplacedProbe) => p.until !== undefined && !p.removed;

/** 定義 p が、記録の途中に外す前に観測したステップが、同じコンポーネントのステップ observed にあるかの文。 */
function observedBeforeNote(p: UnplacedProbe, observed: readonly ObservedStep[]): string {
  const found = observed.some((s) => s.probe === p.id && isBefore(s.time, p.since));
  return found
    ? "その前にこの ID で観測した処理は、トレースに残っています。"
    : "その前にこの ID で観測した処理は、トレースにありません。";
}

/** at が limit より前か。limit がなければ true（since を足す前のトレースでは、外したあとの観測はないので、どの観測も前にある）。 */
const isBefore = (at: Timestamp | undefined, limit: Timestamp | undefined): boolean =>
  limit === undefined || (at !== undefined && toNanos(at) < toNanos(limit));

/** 観測しなかった期間の文。記録の始めから終わりまでなら空。 */
function periodNote(p: UnplacedProbe, observed: readonly ObservedStep[]): string {
  const since = p.since ? `${formatClock(p.since)} ` : undefined;
  const until = p.until ? `${formatClock(p.until)} ` : undefined;
  const before = since === undefined ? "" : `${since}に外しました。${observedBeforeNote(p, observed)}`;
  if (until === undefined) {
    return before;
  }
  return p.removed
    ? `${before}${until}に定義を外したか、使わない状態になりました。そのあとも観測していません。`
    : `${before}${until}に観測を始めました。`;
}

/** 記録を始めたときは外していて、途中で直すか定義をなくしたことの文（until を足す前のトレース）。 */
const endedNote = "記録の途中で定義を変えたので、そのあとは外していません。";
/** 記録を始めたあとに外したことの文（since を足す前のトレース）。起動し直しや定義の変更の前は、観測していたことがある。 */
const startedNote = (p: UnplacedProbe, observed: readonly ObservedStep[]) =>
  `記録を始めたあとに外しました。${observedBeforeNote(p, observed)}`;

/** 観測しなかった1つの定義を画面に出す形にする。note は理由の文のあとに続ける文。 */
export function unplacedItem(p: UnplacedProbe, note = ""): UnplacedItem {
  const reason =
    p.reason === rejectedReason
      ? rejectedSentence(p)
      : unplacedReasonSentence(unplacedReasonFromName(p.reason), p.file, p.lines, p.variables);
  return { id: p.id, where: where(p), reason: reason + note, detail: p.detail };
}

/** トレーサーが定義を外した原因（domain.RejectCause）の文。知らない原因は、元のエラーを見てもらう。 */
function rejectedSentence(p: UnplacedProbe): string {
  switch (p.cause) {
    case "function-missing":
      return "ビルドしたバイナリに、この関数がありません。名前の書き間違いか、今のビルドにない関数です。";
    case "file-missing":
      return `ビルドしたバイナリに、${p.file} のコードがありません。`;
    case "line-missing":
      return "関数の中に、この行で実行するコードがありません。関数の外の行か、コメントや空行のことがあります。";
    case "variable-missing":
      return `条件か取り出す値の式が読む ${p.variables.join("、")} が、この位置で見えません。名前の書き間違いか、まだ値の入っていない変数です（関数の入口で読めるのは引数だけです）。`;
    case "bad-expression":
      return "条件か取り出す値の式を、この位置で評価できません。式の書き方、フィールドの名前、型のどれかが合わないか、式が長すぎます。";
    case "too-many-probes":
      return "同じ位置を観測する定義か、このコンポーネントで観測する位置の合計が多すぎます。多くの場所に埋め込まれた関数は、1つの定義でも多くの位置を使います。使わない定義を外してください。";
    default:
      return "トレーサーがこの定義を観測できないので外しました。";
  }
}

/** 観測するはずだった位置（例: f の入口、f の pkg/a.go の行）。 */
function where(p: UnplacedProbe): string {
  switch (p.point) {
    case "entry":
      return `${p.function} の入口`;
    case "return":
      return `${p.function} の戻り`;
    default:
      return p.file ? `${p.function} の ${p.file} の行` : `${p.function} の行`;
  }
}

/** トレースのページに出す、1つのコンポーネントの取り出さなかった値。 */
export interface MissingValueGroup {
  component: string;
  /** 理由の文と、その理由で取り出さなかった値（例: scheduler-bind の parentGoroutine）。 */
  items: MissingValueItem[];
}

/** 取り出さなかった理由の文と、その理由で取り出さなかった値。 */
export interface MissingValueItem {
  reason: string;
  values: string[];
}

/**
 * トレースの見出しの取り出さなかった値を、コンポーネントの名前の順に並べ、同じ理由の値をまとめる。なければ空を返す。
 */
export function missingValueGroups(header: Header | undefined): MissingValueGroup[] {
  return Object.entries(header?.missingValues ?? {})
    .filter(([, group]) => group.values.length > 0)
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([component, group]) => ({ component, items: missingValueItems(group.values) }));
}

/** 取り出さなかった値を、同じ理由のものにまとめる。 */
export function missingValueItems(values: readonly MissingValue[]): MissingValueItem[] {
  const groups = new Map<string, string[]>();
  for (const v of values) {
    const reason = absentGoroutineField(v.fact);
    groups.set(reason, [...(groups.get(reason) ?? []), `${v.probeId} の ${v.name}`]);
  }
  return [...groups].map(([reason, names]) => ({ reason, values: names }));
}
