import type { Duration } from "@bufbuild/protobuf/wkt";
import { formatDateTime } from "../../api/timestamp";
import { TraceRetentionState, type TraceRetention } from "../../gen/ui/v1/ui_pb";

const days = 24 * 60 * 60;

/** 消すまでの時間（kaidoku-dev の -trace-retention）の表示。1時間に満たない端数は分で出す（例: 7日、12時間、1時間30分）。 */
export function describeKeepingTime(after: Duration): string {
  const seconds = Number(after.seconds);
  if (seconds > 0 && seconds % days === 0) {
    return `${seconds / days}日`;
  }
  const hours = Math.floor(seconds / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  return `${hours > 0 ? `${hours}時間` : ""}${minutes > 0 || hours === 0 ? `${minutes}分` : ""}`;
}

/** トレースがいつ自動で消えるかの文。バックエンドが知らせない（自動で消す仕組みがない）か、知らない分け方のときは undefined。 */
export function describeRetention(retention: TraceRetention | undefined): string | undefined {
  if (!retention) {
    return undefined;
  }
  const after = retention.after ? describeKeepingTime(retention.after) : "一定の時間が";
  switch (retention.state) {
    case TraceRetentionState.LINKED:
      return "ゴールに結んであるので、自動では消えません。";
    case TraceRetentionState.SCHEDULED:
      return `このトレースのバージョンはもう使っていないので、${formatDateTime(retention.expiresAt)} を過ぎると、次に記録を終えたときか、ツールを起動したときに消えます。残すときは、ゴールに結んでください。`;
    case TraceRetentionState.IN_USE:
      return `いま使っているバージョンのトレースなので、まだ消えません。別のバージョンで記録すると、そこから${after}たったあとに消えます。残すときは、ゴールに結んでください。`;
    case TraceRetentionState.RUNNING:
      return `いま動いているバージョンのトレースなので、まだ消えません。ただし、前に別のバージョンに替えたときに期限が決まっていて、記録しないまま別のバージョンに替えると、${formatDateTime(retention.expiresAt)} を過ぎていれば、次に記録を終えたときか、ツールを起動したときに消えます。残すときは、ゴールに結んでください。`;
    case TraceRetentionState.HELD:
      return "読めないゴールかトレースがあり、どのトレースを残すかを確かめられないので、それがなくなるまで自動では消えません。読めないものは、ゴールの一覧とトレースの一覧に出ます。";
    case TraceRetentionState.UNSPECIFIED:
      return undefined;
  }
}
