import { Progress, Stack, Text } from "@mantine/core";
import type { HistoryDownload } from "../gen/ui/v1/ui_pb";
import { formatLogTime } from "../pages/component/logLines";
import { ErrorDetail } from "../ui/ErrorDetail";
import { describeHistory } from "./commandPhase";

/** リポジトリごとの、残りの履歴のダウンロードの状態。 */
export function HistoryDownloads({ histories }: { histories: readonly HistoryDownload[] }) {
  return (
    <Stack component="ul" gap={4} m={0} p={0} style={{ listStyle: "none" }} aria-label="残りの変更履歴のダウンロード">
      {histories.map((h) => {
        const text = describeHistory(h, formatLogTime(h.retryAt));
        return (
          <li key={h.location}>
            <Text size="sm" ff="monospace" style={{ overflowWrap: "anywhere" }}>
              {h.location}
            </Text>
            <Text size="sm">{text}</Text>
            {h.output?.percent !== undefined ? <Progress value={h.output.percent} aria-label={text} /> : null}
            <ErrorDetail text={h.error} />
          </li>
        );
      })}
    </Stack>
  );
}
