import { Text } from "@mantine/core";
import { operationLabel } from "./useRunningOperation";

/**
 * 進行中のクラスタの操作 operation（GetStatusResponse.operation）と、そのあいだできないこと blocked（例: ビルドし直せません）。
 * 押せないボタンのそばに置き、なぜ押せないかを伝える。進行中の操作がなければ何も出さない。
 */
export function RunningOperationNote({ operation, blocked }: { operation: string; blocked: string }) {
  return operation === "" ? null : (
    <Text size="sm" aria-label="進行中の操作">
      {operationLabel(operation)}が進行中です。終わるまで、{blocked}。
    </Text>
  );
}
