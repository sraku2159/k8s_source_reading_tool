import { Alert, Stack, Text } from "@mantine/core";
import type { ComponentState } from "../gen/ui/v1/ui_pb";
import { ErrorDetail } from "../ui/ErrorDetail";

/**
 * 状態を読めないコンポーネントと、その理由、次にすること。1つのコンテナのエージェントにつながらなくても、ほかのコンポーネントの状態は
 * 読める。どれも読めていれば何も出さない。
 */
export function UnreadableStates({ states }: { states: readonly Pick<ComponentState, "component" | "stateError">[] }) {
  const unreadable = states.filter((s) => s.stateError !== "");
  if (unreadable.length === 0) {
    return null;
  }
  return (
    <Alert color="warning" title="状態を読めないコンポーネントがあります">
      <Stack gap="xs">
        <Text size="sm">
          {unreadable.map((s) => s.component).join("、")}{" "}
          は、動いているかが分かりません。このコンポーネントのコンテナが止まっているか、起動し直している途中のときに起きます。読めるようになると、この表示は自動で消えます。
        </Text>
        <Text size="sm">
          コンテナが起動し直すと、中のコンポーネントは止まり、自動では起動しません。「停止」になったら、クラスタを起動し直してください。
        </Text>
        <ErrorDetail text={unreadable.map((s) => s.stateError).join("\n")} />
      </Stack>
    </Alert>
  );
}
