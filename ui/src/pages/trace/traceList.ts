import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { Operation, type SubmittedObject } from "../../gen/trace/v1/trace_pb";
import type { TraceSummary } from "../../gen/ui/v1/ui_pb";

/** URL の検索の項目の名前。送信したオブジェクトの種類（Deployment など）で一覧を絞る（ListTracesRequest.kind）。 */
export const kindParam = "kind";

/** トレースのページの URL。 */
export function traceUrl(traceId: string): string {
  return `/traces/${encodeURIComponent(traceId)}`;
}

/** トレースの一覧の URL。kind を渡すと、その種類で絞る。 */
export function traceListUrl(kind?: string): string {
  return kind ? `/traces?${new URLSearchParams({ [kindParam]: kind }).toString()}` : "/traces";
}

const seconds = (t: Timestamp | undefined): bigint | undefined => t?.seconds;

/**
 * 送信した時刻の新しいものから順に並べた、新しい配列を返す（バックエンドもこの順で返すが、表示の順を
 * ここで決める）。同じ時刻のものは元の順を保ち、時刻のないものは最後に置く。
 */
export function sortNewestFirst(traces: readonly TraceSummary[]): TraceSummary[] {
  const key = (t: TraceSummary) => {
    const s = seconds(t.startedAt);
    return s === undefined ? undefined : s * 1_000_000_000n + BigInt(t.startedAt?.nanos ?? 0);
  };
  return traces.toSorted((a, b) => {
    const ka = key(a);
    const kb = key(b);
    if (ka === kb) {
      return 0;
    }
    if (ka === undefined) {
      return 1;
    }
    if (kb === undefined) {
      return -1;
    }
    return kb > ka ? 1 : -1;
  });
}

/** 送信したオブジェクトの表示（例: apps/v1 Deployment default/web）。core グループは版だけを出す。 */
export function objectLabel(object: SubmittedObject | undefined): string {
  if (!object) {
    return "（送信したオブジェクトが分かりません）";
  }
  const gvk = object.gvk;
  const apiVersion = gvk ? (gvk.group === "" ? gvk.version : `${gvk.group}/${gvk.version}`) : "";
  const name = object.namespace ? `${object.namespace}/${object.name}` : object.name;
  return [apiVersion, gvk?.kind ?? "", name].filter((s) => s !== "").join(" ");
}

const operationLabels: Record<Operation, string> = {
  [Operation.UNSPECIFIED]: "",
  [Operation.CREATE]: "作成",
  [Operation.UPDATE]: "更新",
  [Operation.DELETE]: "削除",
  [Operation.PATCH]: "patch",
  [Operation.APPLY]: "apply",
};

/** 送信の操作の表示名。 */
export function operationLabel(op: Operation | undefined): string {
  return op === undefined ? "" : (operationLabels[op] ?? "");
}
