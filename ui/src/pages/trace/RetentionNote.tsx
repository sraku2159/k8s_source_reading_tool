import { Anchor, Text } from "@mantine/core";
import { useCallback } from "react";
import { Link } from "react-router";
import { useApi } from "../../api/ApiProvider";
import { readNotice } from "../../api/failure";
import { useFetched } from "../../api/loadable";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { describeRetention } from "./retention";

const readFailure = (err: unknown) => readNotice("いつ消えるか", err);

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
  const loaded = useFetched(traceId, fetch, readFailure);
  if (loaded.state === "failed") {
    return (
      <div>
        <Text size="sm" c="dimmed" aria-label="いつ消えるか">
          いつ消えるかを調べられませんでした。ゴールに結んだトレースは、自動では消えません。
        </Text>
        <ErrorDetail text={loaded.failure.detail} />
      </div>
    );
  }
  const text = loaded.state === "loading" ? "いつ消えるかを調べています。" : describeRetention(loaded.retention);
  return text === undefined ? null : (
    <Text size="sm" c="dimmed" aria-label="いつ消えるか">
      {text}
      {loaded.state === "loaded" ? (
        <Anchor component={Link} to="/settings" viewTransition inherit>
          残す日数を変える
        </Anchor>
      ) : null}
    </Text>
  );
}
