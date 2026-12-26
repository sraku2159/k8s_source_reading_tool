import { Alert, Stack, Text } from "@mantine/core";
import type { ComponentState } from "../../gen/ui/v1/ui_pb";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { describeUnfinishedStop, isUnfinishedStop } from "./unfinishedStops";

/**
 * コンポーネントのプロセスを止め終えられないことと、その理由、直し方。止めている途中でないか、止め終えられない理由が届いていなければ
 * 何も出さない。
 */
export function UnfinishedStopAlert({ state }: { state: Pick<ComponentState, "process" | "reason"> | undefined }) {
  if (!state || !isUnfinishedStop(state)) {
    return null;
  }
  return (
    <Alert color="warning" title="プロセスの停止が完了しません">
      <Stack gap="xs">
        <Text size="sm">
          {describeUnfinishedStop(state.reason)}
          ほかのプロセス（Delve などのデバッガ）が ptrace
          でアタッチしていると、強制終了しても、そのプロセスが終わるまで残ります。コンポーネントが止まると、クラスタを起動し直せます。
        </Text>
        <ErrorDetail text={state.reason} />
      </Stack>
    </Alert>
  );
}
