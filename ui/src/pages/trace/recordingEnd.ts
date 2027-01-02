import { RecordingEndReason } from "../../gen/ui/v1/ui_pb";

/**
 * 記録が終わった理由を、「…ため」で終わる文にする。知らない理由（新しいバックエンドの値など）なら undefined。
 * 自動で終えるまでの時間は設定で変えられ、記録したときの値はトレースに残らないので、長さは書かない。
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
      return "新しいステップが、「ツールの設定」で決めた時間のあいだ届かなかったため";
    case RecordingEndReason.MAX_DURATION:
      return "記録の長さが、「ツールの設定」で決めた上限に達したため（ブレークポイントで止まっていた時間は数えません）";
    case RecordingEndReason.TARGETS_ENDED:
      return "記録していたコンポーネントがすべて終わり、起動し直されなかったため";
    default:
      return undefined;
  }
}
