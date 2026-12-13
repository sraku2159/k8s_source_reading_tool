import { Code, ConnectError } from "@connectrpc/connect";
import {
  RecordingFailureReason,
  RecordingStartFailureSchema,
  type ObjectKind,
  type RecordingStartFailure,
} from "../../gen/ui/v1/ui_pb";

/** 送信の操作（SubmitObjectRequest.operation、domain.Operation）。 */
export type Operation = "create" | "update" | "delete";

/** 選べる操作と、その表示名。 */
export const operations: readonly { value: Operation; label: string }[] = [
  { value: "create", label: "作成" },
  { value: "update", label: "更新" },
  { value: "delete", label: "削除" },
];

/** 種類を見分けるキー（group/version/kind）。core グループでは group が空になる。 */
export function kindKey(k: Pick<ObjectKind, "group" | "version" | "kind">): string {
  return `${k.group}/${k.version}/${k.kind}`;
}

/** 種類の表示名（例: apps/v1 Deployment）。core グループは版だけを出す（例: v1 Pod）。 */
export function kindLabel(k: Pick<ObjectKind, "group" | "version" | "kind">): string {
  const apiVersion = k.group === "" ? k.version : `${k.group}/${k.version}`;
  return `${apiVersion} ${k.kind}`;
}

/** 種類を表示名の順に並べた、新しい配列を返す。 */
export function sortKinds(kinds: readonly ObjectKind[]): ObjectKind[] {
  return kinds.toSorted((a, b) => kindLabel(a).localeCompare(kindLabel(b)));
}

/** Connect の誤りの種類ごとの説明。ここにない種類は、種類の名前と文だけを出す。 */
const codeDescriptions: Partial<Record<Code, string>> = {
  [Code.InvalidArgument]: "マニフェストに誤りがあるか、kube-apiserver が受け付けませんでした",
  [Code.AlreadyExists]: "同じ名前のオブジェクトがすでにあります",
  [Code.NotFound]: "対象が見つかりません",
  [Code.FailedPrecondition]: "クラスタの準備ができていません。クラスタを起動してから試してください",
  [Code.Unavailable]: "バックエンドにつながりません",
  [Code.Internal]: "バックエンドで誤りが起きました",
};

/** Connect の誤りの種類の名前（例: Code.AlreadyExists は already_exists）。 */
export function codeName(code: Code): string {
  return Code[code].replace(/(?<!^)([A-Z])/g, "_$1").toLowerCase();
}

/** 操作 action（例: 送信）に失敗したときの文。Connect の誤りの種類と、バックエンドの文を含める。 */
export function describeFailure(action: string, err: unknown): string {
  const e = ConnectError.from(err);
  const reason = codeDescriptions[e.code];
  const head = reason ? `${action}に失敗しました。${reason}` : `${action}に失敗しました`;
  return `${head}（${codeName(e.code)}）: ${e.rawMessage}`;
}

/** 記録を始められなかった理由の種類ごとの説明（docs/decisions/0017-submit-when-recording-fails.md）。 */
const recordingReasonLabels: Record<RecordingFailureReason, string> = {
  [RecordingFailureReason.UNSPECIFIED]: "理由が分かりません",
  [RecordingFailureReason.TRACEFS_MISSING]: "箱に tracefs がありません（/sys/kernel/tracing がマウントされていません）",
  [RecordingFailureReason.PERMISSION_DENIED]: "eBPF の読み込みか uprobe の取り付けを権限で断られました",
  [RecordingFailureReason.AGENT_UNREACHABLE]: "箱のエージェントにつながりません",
  [RecordingFailureReason.OTHER]: "そのほかの理由です",
};

/**
 * 送信の誤り err が、記録を始められなかったために送らなかったものなら、その理由を返す。そうでなければ空の配列を返す。
 * バックエンドは、記録を始められなかったとき failed_precondition に RecordingStartFailure を詳細として付ける。
 */
export function recordingFailures(err: unknown): RecordingStartFailure[] {
  const e = ConnectError.from(err);
  if (e.code !== Code.FailedPrecondition) {
    return [];
  }
  return e.findDetails(RecordingStartFailureSchema);
}

/** 記録を始められなかった理由 f の1行の説明（例: etcd: 箱に tracefs がありません…）。 */
export function describeRecordingFailure(f: RecordingStartFailure): string {
  const reason = recordingReasonLabels[f.reason] ?? recordingReasonLabels[RecordingFailureReason.UNSPECIFIED];
  const where = f.component === "" ? "" : `${f.component}: `;
  return `${where}${reason}`;
}
