import { Alert, Button, Group, Stack, Text } from "@mantine/core";
import { formatClock } from "../../api/timestamp";
import type { BreakpointStopped } from "../../gen/ui/v1/ui_pb";
import { actionIcons } from "../../ui/icons";
import { Glyph } from "../../ui/Glyph";
import { stopKey } from "../breakpoint/breakpoints";

const typingNotes = {
  editing: "ソースを書き換えている途中なので、自動では表示していません。表示しても、書き換えは残ります。",
  form: "「観測する箇所」のフォームに入力している途中かもしれないので、自動では表示していません。表示すると「ブレークポイント」のタブに替わり、フォームに入力したものは消えます。",
} as const;

/**
 * 止まっているのに、止まった行のコードを出していないコンポーネントの通知と、コードを出すボタン。読む画面の真ん中の上に出す。
 * 読む画面を開く前から止まっていたもの、文字を打っている途中かもしれないときに止まったもの、別の止まった行を出しているあいだに止まったもの、
 * 「ステップのコードに戻る」で閉じたものが並ぶ。
 */
export function WaitingStops({
  stops,
  typing,
  onOpen,
}: {
  stops: readonly BreakpointStopped[];
  /** 自動で表示しない理由。editing はソースを書き換えている途中、form はフォームのあるタブを開いている。 */
  typing: "editing" | "form" | undefined;
  onOpen: (stop: string) => void;
}) {
  return stops.length === 0 ? null : (
    <Alert color="info" role="status" aria-label="コードを出していない止まったコンポーネント">
      <Stack gap="xs">
        {stops.map((stop) => (
          <Group key={stopKey(stop)} gap="xs" justify="space-between">
            <Text size="sm" style={{ flex: "1 1 16em" }}>
              {stop.component} が、{formatClock(stop.time)} からブレークポイントで止まっています。
            </Text>
            <Button
              leftSection={<Glyph icon={actionIcons.openFile} size="small" />}
              size="compact-sm"
              variant="default"
              onClick={() => onOpen(stopKey(stop))}
            >
              {stop.component} の止まった行を表示する
            </Button>
          </Group>
        ))}
        {typing ? (
          <Text size="xs" c="dimmed">
            {typingNotes[typing]}
          </Text>
        ) : null}
      </Stack>
    </Alert>
  );
}
