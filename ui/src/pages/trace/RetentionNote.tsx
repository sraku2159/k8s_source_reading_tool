import { Text } from "@mantine/core";
import { useCallback } from "react";
import { useApi } from "../../api/ApiProvider";
import { errorText } from "../../api/failure";
import { useFetched } from "../../api/loadable";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { describeRetention } from "./retention";

/**
 * トレース traceId がいつ自動で消えるか。調べるのにすべてのトレースを読むので、トレースの表示を待たせないように、別に読む。自動で消す
 * 仕組みがなければ何も出さない。
 */
export function RetentionNote({ traceId }: { traceId: string }) {
  const { traces } = useApi();
  const fetch = useCallback(
    (signal: AbortSignal) =>
      traces.getTraceRetention({ id: traceId }, { signal }).then(({ retention }) => ({ retention })),
    [traces, traceId],
  );
  const loaded = useFetched(traceId, fetch, errorText);
  if (loaded.state === "failed") {
    return (
      <div>
        <Text size="sm" c="dimmed" aria-label="いつ消えるか">
          いつ消えるかを調べられませんでした。ゴールに結んだトレースは、自動では消えません。
        </Text>
        <ErrorDetail text={loaded.message} />
      </div>
    );
  }
  const text = loaded.state === "loading" ? "いつ消えるかを調べています。" : describeRetention(loaded.retention);
  return text === undefined ? null : (
    <Text size="sm" c="dimmed" aria-label="いつ消えるか">
      {text}
    </Text>
  );
}
