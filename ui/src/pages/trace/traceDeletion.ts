import { Code, ConnectError } from "@connectrpc/connect";
import { failureNotice, isUnreachable, originalError, type FailureNotice } from "../../api/failure";
import { formatBytes } from "../../api/bytes";
import { unreadableIn } from "../../api/unreadable";
import { formatDateTime } from "../../api/timestamp";
import { TraceKeepReason, type KeptTrace, type TraceExpiry } from "../../gen/ui/v1/ui_pb";
import { toNanos } from "./traceView";

/** 消せずに残ったトレース1つと、その理由。 */
export interface DeletionFailure {
  id: string;
  failure: FailureNotice;
}

/** まとめて消す操作の、ここまでの結果。 */
export interface DeletionProgress {
  /** 消した数。 */
  deleted: number;
  /** 一緒に消したスナップショットの数。 */
  captures: number;
  /** 消そうとしたときには、もう消えていた数（ほかのタブで消したか、自動で消えた）。 */
  gone: number;
  failed: readonly DeletionFailure[];
  /** まだ試していない ID。途中でやめると残る。 */
  rest: readonly string[];
}

/** まだ1つも消していない状態。 */
export function startOf(ids: readonly string[]): DeletionProgress {
  return { deleted: 0, captures: 0, gone: 0, failed: [], rest: ids };
}

/** 試し終えた数。 */
export function triedCount(p: DeletionProgress): number {
  return p.deleted + p.gone + p.failed.length;
}

/** 消せなかった理由の通知。 */
export function describeDeleteError(err: unknown): FailureNotice {
  const unreadable = unreadableIn(err);
  if (unreadable.length > 0) {
    const reason = unreadable.some((u) => u.kind === "goal")
      ? "読めないゴールがあり、それに結んであるかを確かめられないので、残しました"
      : "トレースの一部を読めず、一緒に消すスナップショットが分からないので、残しました。トレースのページを開くと、ファイルの場所が分かります";
    return { text: `トレースの削除に失敗しました。${reason}。`, detail: originalError(err) };
  }
  return failureNotice("トレースの削除", err, {
    [Code.Aborted]: "確かめたあとでゴールに結ばれたので、残しました",
    [Code.FailedPrecondition]:
      "記録の結果をまだ保存し終えていないか、一緒に消すスナップショットを消せる状態ではないので、残しました",
    [Code.Internal]:
      "一緒に消すスナップショットか、トレースのファイルを消せなかったので、残しました。原因は「元のエラーを見る」で確かめてください",
  });
}

/** 先頭の1つ（rest[0]）を試した結果を p に足す。outcome は、消したスナップショットの数か、失敗のエラー。 */
export function afterOne(p: DeletionProgress, outcome: { captures: number } | { error: unknown }): DeletionProgress {
  const [id = "", ...rest] = p.rest;
  if ("captures" in outcome) {
    return { ...p, deleted: p.deleted + 1, captures: p.captures + outcome.captures, rest };
  }
  if (ConnectError.from(outcome.error).code === Code.NotFound) {
    return { ...p, gone: p.gone + 1, rest };
  }
  return { ...p, failed: [...p.failed, { id, failure: describeDeleteError(outcome.error) }], rest };
}

/**
 * ids を1つずつ順に消し、1つ終わるごとに onProgress に渡す。1つが消せなくても残りは続ける。signal が止まったら、試している
 * 1つを終えてからやめる。バックエンドにつながらなければ、残りも同じなので、試した1つを残りに戻してやめ、unreachable に理由を入れる。
 * 1つずつにするのは、進み具合を出し、途中でやめても、どこまで消したかが分かるようにするため。
 */
export async function deleteTraces(
  ids: readonly string[],
  deleteOne: (id: string) => Promise<{ captures: number }>,
  onProgress: (p: DeletionProgress) => void,
  signal: AbortSignal,
): Promise<{ progress: DeletionProgress; unreachable?: FailureNotice }> {
  let p = startOf(ids);
  for (const id of ids) {
    if (signal.aborted) {
      break;
    }
    const outcome = await deleteOne(id).catch((error: unknown) => ({ error }));
    if ("error" in outcome && isUnreachable(outcome.error)) {
      return { progress: p, unreachable: describeDeleteError(outcome.error) };
    }
    p = afterOne(p, outcome);
    onProgress(p);
  }
  return { progress: p };
}

/** 残すトレースを理由ごとにまとめたもの。text は理由と、消したいときにできること。 */
export interface KeptGroup {
  reason: TraceKeepReason;
  text: string;
  ids: string[];
}

function keptText(reason: TraceKeepReason, goals: readonly string[]): string {
  switch (reason) {
    case TraceKeepReason.LINKED:
      return `ゴールに結んであるので残します（${goals.map((g) => `「${g}」`).join("、")}）。ゴールを消すと、結んでいたトレースも消せるようになります。`;
    case TraceKeepReason.UNFINISHED:
      return "記録の途中か、記録の結果をまだ保存し終えていないので残します。結果を保存し終えると消せるようになります（ディスクの空きが足りずに保存できないときは、空くと自動でやり直します）。";
    case TraceKeepReason.UNKNOWN_LINK:
      return "読めないゴールがあり、それに結んであるかを確かめられないので残します。";
    default:
      return "残します。";
  }
}

/** 残すトレースを、理由ごとにまとめる。理由の順は、初めに出てきた順。 */
export function groupKept(kept: readonly Pick<KeptTrace, "id" | "reason" | "goalTitles">[]): KeptGroup[] {
  const reasons = [...new Set(kept.map((k) => k.reason))];
  return reasons.map((reason) => {
    const items = kept.filter((k) => k.reason === reason);
    return {
      reason,
      text: keptText(reason, [...new Set(items.flatMap((k) => k.goalTitles))]),
      ids: items.map((k) => k.id),
    };
  });
}

/** 一緒に消える、関数の入口で取ったスナップショットの文。 */
export function describeCaptures(captures: number, diskUsage: bigint): string {
  if (captures === 0) {
    return "一緒に消えるスナップショットはありません。";
  }
  const size = diskUsage > 0n ? `（約 ${formatBytes(diskUsage)}）` : "";
  return `関数の入口で取ったスナップショット ${captures} 個${size}も一緒に消えます。`;
}

/**
 * 残るトレースのうち、自動で消える期限が決まるか早まるもの（PreviewTraceDeletionResponse.sooner）の文。なければ undefined。now は今の
 * 時刻（ミリ秒）。
 */
export function describeSooner(sooner: readonly TraceExpiry[], now: number): string | undefined {
  const times = sooner.flatMap((e) => (e.expiresAt ? [e.expiresAt] : []));
  const first = times.toSorted((a, b) => (toNanos(a) < toNanos(b) ? -1 : 1))[0];
  if (first === undefined) {
    return undefined;
  }
  const overdue = times.filter((t) => toNanos(t) <= BigInt(now) * 1_000_000n).length;
  return [
    `選ばずに残るトレースのうち ${sooner.length} 件は、同じバージョンのもっと新しいトレースが消えるので、自動で消える期限が早くなります。`,
    overdue > 0
      ? `そのうち ${overdue} 件は期限を過ぎるので、次に記録を終えたときか、次にバックエンドを起動したときに消えます。`
      : `一番早いものは ${formatDateTime(first)} です。`,
  ].join("");
}

/**
 * 終わったあとの通知。何件消したか、やめたか、もう消えていたかを書く。lost は、バックエンドにつながらなくなって止まったこと。応答を受け取れな
 * かった1件は、消えたかどうかが分からない。
 */
export function describeDone(p: DeletionProgress, lost = false): string {
  return [
    `${p.deleted} 件のトレースを消しました。`,
    p.captures > 0 ? `関数の入口で取ったスナップショットも ${p.captures} 個消しました。` : "",
    p.gone > 0 ? `${p.gone} 件は、もう消えていました。` : "",
    p.rest.length === 0
      ? ""
      : lost
        ? `残りの ${p.rest.length} 件は消していません（最後に試した1件だけは、消えているかもしれません）。`
        : `途中で止めたので、残りの ${p.rest.length} 件は消していません。`,
  ].join("");
}
