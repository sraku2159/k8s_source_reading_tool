import { Code, ConnectError } from "@connectrpc/connect";
import {
  RecordingFailureReason,
  RecordingStartFailureSchema,
  type ObjectKind,
  type RecordingStartFailure,
} from "../../gen/ui/v1/ui_pb";
import { failureNotice, type FailureNotice, type FailureReasons } from "../../api/failure";
import type { DescribedItem } from "../../ui/describedItems";
import { readManifest } from "./manifest";

/** 送信の操作（SubmitObjectRequest.operation、domain.Operation）。 */
export type Operation = "create" | "update" | "delete" | "patch" | "apply";

/** 選べる操作1つ。label は選ぶところの名前、done は送ったあとの結果の見出し、note は選んだときに出す説明。 */
export interface OperationChoice {
  value: Operation;
  label: string;
  done: string;
  note?: string;
}

/** 選べる操作。patch と apply は kubectl の言い方のまま出す。 */
export const operations: readonly OperationChoice[] = [
  { value: "create", label: "作成", done: "作成しました" },
  { value: "update", label: "更新", done: "更新しました" },
  { value: "delete", label: "削除", done: "削除しました" },
  {
    value: "patch",
    label: "patch",
    done: "patch を送りました",
    note: "エディタのマニフェストを、今のオブジェクトに重ねる差分として送ります。apiVersion、kind、metadata.name は残してください。",
  },
  {
    value: "apply",
    label: "apply",
    done: "apply を送りました",
    note: "Server-Side Apply で、--force-conflicts を付けて送ります。コントローラや kubectl など、ほかのフィールドマネージャーが管理しているフィールドも上書きします。",
  },
];

/** 種類を見分けるキー（group/version/kind）。core グループでは group が空になる。 */
export function kindKey(k: Pick<ObjectKind, "group" | "version" | "kind">): string {
  return `${k.group}/${k.version}/${k.kind}`;
}

/** 種類の表示名（例: apps/v1 Deployment）。core グループはバージョンだけを出す（例: v1 Pod）。 */
export function kindLabel(k: Pick<ObjectKind, "group" | "version" | "kind">): string {
  const apiVersion = k.group === "" ? k.version : `${k.group}/${k.version}`;
  return `${apiVersion} ${k.kind}`;
}

/**
 * マニフェストの apiVersion と kind に合う種類を kinds から選ぶ。読めないとき、合うものがないときは undefined。
 * ゴールの「送る YAML」を送信のページに読み込んだとき、種類を選び直さずに済むように使う。
 */
export function kindOfManifest(manifest: string, kinds: readonly ObjectKind[]): ObjectKind | undefined {
  const read = readManifest(manifest);
  if (read.state !== "ok") {
    return undefined;
  }
  const { apiVersion, kind } = read.value;
  if (typeof apiVersion !== "string" || typeof kind !== "string") {
    return undefined;
  }
  const slash = apiVersion.lastIndexOf("/");
  const group = slash < 0 ? "" : apiVersion.slice(0, slash);
  const version = apiVersion.slice(slash + 1);
  return kinds.find((k) => k.group === group && k.version === version && k.kind === kind);
}

/** 種類を表示名の順に並べた、新しい配列を返す。 */
export function sortKinds(kinds: readonly ObjectKind[]): ObjectKind[] {
  return kinds.toSorted((a, b) => kindLabel(a).localeCompare(kindLabel(b)));
}

/**
 * 種類を、DescribedPicker に渡す項目にする。descriptions は kindKey ごとの説明。まだ読んでいない種類と、読めなかった種類は
 * 入っていない。selected は今選んでいる種類で、「選択中」のバッジを付ける。
 */
export function kindChoices(
  kinds: readonly ObjectKind[],
  selected: ObjectKind | undefined,
  descriptions: ReadonlyMap<string, string>,
): DescribedItem[] {
  const current = selected && kindKey(selected);
  return kinds.map((k) => {
    const key = kindKey(k);
    return {
      value: key,
      label: kindLabel(k),
      badge: key === current ? { text: "選択中", color: "accent" } : undefined,
      description: descriptions.get(key),
    };
  });
}

/** Connect のエラーの種類ごとの説明。ここにない種類は、種類の名前と文だけを出す。 */
const codeDescriptions: FailureReasons = {
  [Code.InvalidArgument]: "マニフェストが正しくないか、kube-apiserver が受け付けませんでした",
  [Code.AlreadyExists]: "同じ名前のオブジェクトがすでにあります",
  [Code.NotFound]: "対象が見つかりません",
  [Code.FailedPrecondition]: "クラスタの準備ができていません。クラスタを起動してから試してください",
  // 前の失敗した送信の記録を、待っても終えられなかったとき（docs/decisions/0020-submit-when-recording-fails.md）。
  [Code.Aborted]: "前に失敗した送信の記録を終えている途中です。少し待ってから、もう一度送ってください",
  [Code.Internal]: "バックエンドでエラーが起きました",
};

/** 操作 action（例: 送信）に失敗したときの文。Connect のエラーの種類と、バックエンドの文を含める。 */
export function describeFailure(action: string, err: unknown): FailureNotice {
  return failureNotice(action, err, codeDescriptions);
}

/**
 * 失敗した送信のために始めた記録が、どうなったかの説明。キーは、画面の API がエラーのメタデータで運ぶ状態
 * （internal/adapter/httpapi/submissions.go の recordingState）。トレースへのリンクのあとに続ける。
 */
const failedRecordingNotes: Readonly<Record<string, string>> = {
  ended: "は終えました。次に送るオブジェクトは、新しい記録に入ります。",
  incomplete:
    "は終えましたが、終えるときにエラーが起きたので、トレースがそろっていないことがあります。次に送るオブジェクトは、新しい記録に入ります。",
  continuing:
    "は続いています。時間切れなどで、オブジェクトが作られたかどうか分からないためです。このあとの処理も、このトレースに入ります。すぐに次を送るときは、先に「記録を止める」を押してください。",
  ending: "を終えようとしましたが、まだ終わっていません。終わってから、次のオブジェクトを送ってください。",
};

/** 失敗した送信のために始めた記録。note は、その記録がどうなったか。 */
export interface FailedRecording {
  traceId: string;
  note: string;
}

/** 送信のエラー err が運ぶ、その送信のために始めた記録。なければ undefined。 */
export function failedRecording(err: unknown): FailedRecording | undefined {
  const { metadata } = ConnectError.from(err);
  const traceId = metadata.get("Kaidoku-Failed-Recording");
  const state = metadata.get("Kaidoku-Failed-Recording-State") ?? "";
  if (!traceId || !Object.hasOwn(failedRecordingNotes, state)) {
    return undefined;
  }
  return { traceId, note: failedRecordingNotes[state] ?? "" };
}

/**
 * 失敗した送信 err が運ぶ、記録の前に消したスナップショットの ID（internal/adapter/httpapi/capturespace.go の
 * evictedCapturesHeader）。消していなければ空。
 */
export function evictedCaptures(err: unknown): string[] {
  return ConnectError.from(err).metadata.get("Kaidoku-Evicted-Captures")?.split(",") ?? [];
}

/** 記録を始められなかった理由の種類ごとの説明（docs/decisions/0020-submit-when-recording-fails.md）。 */
const recordingReasonLabels: Record<RecordingFailureReason, string> = {
  [RecordingFailureReason.UNSPECIFIED]: "理由が分かりません",
  [RecordingFailureReason.TRACEFS_MISSING]:
    "コンポーネントのコンテナに tracefs がありません（/sys/kernel/tracing がマウントされていません）",
  [RecordingFailureReason.PERMISSION_DENIED]: "eBPF の読み込みか uprobe のアタッチを、権限が足りずに断られました",
  [RecordingFailureReason.AGENT_UNREACHABLE]: "コンポーネントのコンテナのエージェントにつながりません",
  [RecordingFailureReason.COMPONENTS_EXITED]:
    "観測するコンポーネントのプロセスが、どれも終わっています。クラスタを起動し直してください",
  [RecordingFailureReason.OTHER]: "そのほかの理由です",
};

/**
 * 送信のエラー err が、記録を始められなかったために送らなかったものなら、その理由を返す。そうでなければ空の配列を返す。
 * バックエンドは、記録を始められなかったとき failed_precondition に RecordingStartFailure を詳細として付ける。
 */
export function recordingFailures(err: unknown): RecordingStartFailure[] {
  const e = ConnectError.from(err);
  if (e.code !== Code.FailedPrecondition) {
    return [];
  }
  return e.findDetails(RecordingStartFailureSchema);
}

/** 記録を始められなかった理由 f の1行の説明（例: etcd: コンポーネントのコンテナに tracefs がありません…）。 */
export function describeRecordingFailure(f: RecordingStartFailure): string {
  const reason = recordingReasonLabels[f.reason] ?? recordingReasonLabels[RecordingFailureReason.UNSPECIFIED];
  const where = f.component === "" ? "" : `${f.component}: `;
  return `${where}${reason}`;
}
