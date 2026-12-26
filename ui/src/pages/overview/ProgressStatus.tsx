import { Alert, Group, Loader, Stack, Text } from "@mantine/core";
import { useState } from "react";
import type { ClusterProgress, ComponentState } from "../../gen/ui/v1/ui_pb";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { describeProgress, describeProgressFailure } from "./progress";
import { unfinishedStops } from "./unfinishedStops";

/**
 * 届いた最新の手順。実行中は読み込み中の表示を添え、失敗したらその理由を出す。プロセスを止め終えられなかった失敗は、そのあと
 * 止まったら（states）、もう一度操作できることに変える。
 */
export function ProgressStatus({ progress, states }: { progress: ClusterProgress; states: readonly ComponentState[] }) {
  const stuck = unfinishedStops(states).stuck.map(({ name }) => name);
  const [wasStuck, setWasStuck] = useState<readonly string[]>(stuck);
  if (stuck.length > 0 && stuck.join() !== wasStuck.join()) {
    setWasStuck(stuck);
  }
  const gone = progress.errorKind === "unfinished-stop" && wasStuck.length > 0 && stuck.length === 0;
  return (
    <>
      <Group gap="xs">
        {progress.status === "started" ? <Loader size="xs" /> : null}
        <Text size="sm" aria-label="手順">
          {describeProgress(progress)}
        </Text>
      </Group>
      {progress.status !== "failed" ? null : gone ? (
        <Text size="sm" role="status">
          停止が完了しなかった {wasStuck.join("、")} は、そのあと止まりました。クラスタを停止し直すか、起動し直せます。
        </Text>
      ) : (
        <Alert color="danger" aria-label="手順の失敗">
          <Stack gap="xs">
            <span>{describeProgressFailure(progress)}</span>
            <ErrorDetail text={progress.error} />
          </Stack>
        </Alert>
      )}
    </>
  );
}
