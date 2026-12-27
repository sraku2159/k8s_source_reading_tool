import type { FailureNotice } from "../../api/failure";
import type { Unreadable } from "../../gen/ui/v1/ui_pb";
import { FailureAlert } from "../../ui/FailureAlert";
import { UnreadableNotice } from "../../ui/UnreadableNotice";

/**
 * トレースを取れなかったことの知らせ（TraceState の failed）。保存先にあるのに読めないトレースなら、場所と、どうすればよいかも出す。
 */
export function TraceFailure({ failed }: { failed: { failure: FailureNotice; unreadable: readonly Unreadable[] } }) {
  return failed.unreadable.length > 0 ? (
    <UnreadableNotice items={failed.unreadable} opened />
  ) : (
    <FailureAlert failure={failed.failure} />
  );
}
