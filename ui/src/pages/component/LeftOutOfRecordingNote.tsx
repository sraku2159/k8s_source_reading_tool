import { Text } from "@mantine/core";
import { useRecording } from "../trace/useRecording";

/**
 * 記録の途中にビルドし直すかクラスタを起動し直すと、新しいプロセスがその記録に入らないこと（docs/decisions/0037-hold-at-start.md の4）。
 * 起動し直すボタンのそばに置く。記録の途中でなければ何も出さない。起動の記録（起動するコンポーネントを記録しているもの）の途中にも出さない。
 */
export function LeftOutOfRecordingNote() {
  const { status } = useRecording();
  return status.state === "recording" && status.startup.length === 0 ? (
    <Text size="sm" aria-label="記録への影響">
      いま記録している途中です。新しいプロセスは、ソースや設定値が記録を始めたときと違うことがあるので、そのステップはこの記録には入りません。続きを読みたいときは、いまの記録を終え、起動し直したあとで記録を始めてください。
    </Text>
  ) : null;
}
