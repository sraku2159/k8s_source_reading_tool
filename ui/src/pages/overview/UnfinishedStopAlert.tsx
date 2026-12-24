import { Alert, Code, Stack, Text } from "@mantine/core";
import type { ComponentState } from "../../gen/ui/v1/ui_pb";
import { isUnfinishedStop } from "./unfinishedStops";

/**
 * コンポーネントのプロセスを止め終えられないことと、その理由、直し方。止めている途中でないか、止め終えられない理由が届いていなければ
 * 何も出さない。
 */
export function UnfinishedStopAlert({ state }: { state: Pick<ComponentState, "process" | "reason"> | undefined }) {
  if (!state || !isUnfinishedStop(state)) {
    return null;
  }
  return (
    <Alert color="warning" title="プロセスを止め終えられません">
      <Stack gap="xs">
        <Text size="sm">
          強制終了しましたが、プロセスがまだ残っています。ほかのプロセス（Delve などのデバッガ）が ptrace
          で取り付いていると、そのプロセスが終わるまで残ります。理由にその名前が出ていれば、それを終わらせてください。コンポーネントが止まると、クラスタを起動し直せます。
        </Text>
        <Text size="sm">
          理由: <Code style={{ overflowWrap: "anywhere" }}>{state.reason}</Code>
        </Text>
      </Stack>
    </Alert>
  );
}
