import { Alert, Stack, Text } from "@mantine/core";
import type { RestoreProblem } from "../../gen/ui/v1/ui_pb";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { groupNotRestored } from "./notRestored";

/**
 * このツールを起動し直したあとに、前の起動の内容を読み戻せなかったこと（#993）。コンポーネントが「起動中」でも操作できない理由と、
 * 直し方を出す。すべて読み戻せていれば何も出さない。
 */
export function NotRestoredAlert({ problems }: { problems: readonly RestoreProblem[] }) {
  if (problems.length === 0) {
    return null;
  }
  return (
    <Alert color="warning" title="前の起動の内容を読み戻せませんでした">
      <Stack gap="xs">
        <Text size="sm">
          {problems.some((p) => p.component === "")
            ? "このツールを起動し直したので、クラスタを起動し直すまで、ビルドのし直し、設定値の表示、記録、ブレークポイントは使えません。"
            : "このツールを起動し直したので、次のコンポーネントでは、クラスタを起動し直すまで、ビルドのし直し、設定値の表示、記録、ブレークポイントは使えません。ほかのコンポーネントでは使えます。"}
        </Text>
        {groupNotRestored(problems).map(({ names, reason, details }) => (
          <Stack key={reason} gap={2}>
            <Text size="sm">
              {names.length > 0 ? `${names.join("、")}: ` : ""}
              {reason}
            </Text>
            <ErrorDetail text={details.join("\n")} />
          </Stack>
        ))}
      </Stack>
    </Alert>
  );
}
