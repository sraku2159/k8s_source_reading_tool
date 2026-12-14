import { Paper, Stack, Text, Title } from "@mantine/core";
import type { Trace } from "../../gen/ui/v1/ui_pb";
import { FactList } from "../submit/FactList";
import { summaryRows } from "./overhead";

/**
 * トレースに入った追跡のオーバーヘッドのまとめ（#396）。差は「追跡したとき − 追跡しないとき」。2つの範囲は意味が違うので、
 * どちらの範囲かを書いて出す。オーバーヘッドを測ったトレースでなければ何も出さない。
 */
export function OverheadSummaryView({ trace }: { trace: Trace }) {
  if (!trace.overheadSummary) {
    return null;
  }
  return (
    <Paper component="section" aria-label="追跡のオーバーヘッド" withBorder p="sm" radius="sm">
      <Stack gap="sm">
        <Title order={2} size="h3">
          追跡のオーバーヘッド
        </Title>
        <FactList facts={summaryRows(trace.overheadSummary, trace.result?.overhead)} />
        <Text size="xs" c="dimmed">
          差は「追跡したときの時間 − 追跡しないときの時間」です。差の中央値の95%信頼区間は、本当の差の中央値が95%
          の確からしさで入る範囲です。差の四分位範囲は、測った差の半分が入る範囲で、測るたびのばらつきを表します。
        </Text>
      </Stack>
    </Paper>
  );
}
