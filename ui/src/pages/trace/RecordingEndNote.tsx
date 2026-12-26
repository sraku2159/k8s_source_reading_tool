import { Anchor, Text } from "@mantine/core";
import { Link } from "react-router";
import { formatDateTime } from "../../api/timestamp";
import type { RecordingEnd } from "../../gen/ui/v1/ui_pb";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { describeEndReason } from "./recordingEnd";
import { traceUrl } from "./traceList";

/**
 * 記録が終わった時刻と理由。linkToTrace なら、どのトレースかをリンクで出す（そのトレースのページの外に置くとき）。理由が
 * 分からなければ、時刻だけを出す。
 */
export function RecordingEndNote({ end, linkToTrace = false }: { end: RecordingEnd; linkToTrace?: boolean }) {
  const reason = describeEndReason(end.reason);
  return (
    <Text component="div" size="sm" c={end.error ? "danger" : "dimmed"} aria-label="記録が終わった理由">
      {linkToTrace ? (
        <>
          最後の記録（
          <Anchor component={Link} to={traceUrl(end.traceId)} inherit>
            トレース {end.traceId}
          </Anchor>
          ）は
        </>
      ) : (
        "この記録は"
      )}
      {formatDateTime(end.endedAt)} に終わりました。{reason ? `${reason}です。` : null}
      {end.error ? "終えるときにエラーが起きたので、トレースがそろっていないことがあります。" : null}
      <ErrorDetail text={end.error} />
    </Text>
  );
}
