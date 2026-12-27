import { RecordingEndReason } from "../../gen/ui/v1/ui_pb";

/**
 * 記録が終わった理由を、「…ため」で終わる文にする。知らない理由（新しいバックエンドの値など）なら undefined。
 * 10秒と2分は、バックエンドの時間のデフォルト値（usecase の DefaultQuietPeriod と DefaultMaxDuration）に合わせる。
 */
export function describeEndReason(reason: RecordingEndReason): string | undefined {
  switch (reason) {
    case RecordingEndReason.REQUESTED:
      return "記録を終える操作をしたか、オーバーヘッドの測定が終わったため";
    case RecordingEndReason.BY_STARTER:
      return "記録を始めたあとにゴールに入れられなかったか、送信に失敗したか、成否の分からない送信のあとで次を送ったため";
    case RecordingEndReason.START_DONE:
      return "起動の操作が終わったため";
    case RecordingEndReason.QUIET:
      return "新しいステップが10秒以上届かなかったため";
    case RecordingEndReason.MAX_DURATION:
      return "記録の上限の2分に達したため（ブレークポイントで止まっていた時間は数えません）";
    case RecordingEndReason.TARGETS_ENDED:
      return "記録していたコンポーネントがすべて終わり、起動し直されなかったため";
    default:
      return undefined;
  }
}
