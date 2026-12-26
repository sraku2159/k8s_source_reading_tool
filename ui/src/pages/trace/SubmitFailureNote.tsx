import { Alert, Stack, Text } from "@mantine/core";
import { ErrorDetail } from "../../ui/ErrorDetail";
import type { SubmitFailure } from "../../gen/trace/v1/trace_pb";

/**
 * 記録を始めた送信が失敗したこと（#969）。成功した送信のトレースと見分けられるように、オブジェクトが作られたかと、理由（元のエラー）を出す。
 */
export function SubmitFailureNote({ failure }: { failure: SubmitFailure }) {
  return (
    <Alert color="danger" title="この送信に失敗しました">
      <Stack gap="xs">
        <Text size="sm">
          {failure.outcomeUnknown
            ? "送信の応答を受け取れなかったので、オブジェクトが作られたか（変わったか）は分かりません。作られていれば、続きの処理も下のステップに入っています。"
            : "断られたので、オブジェクトは作られていません（変わっていません）。下のステップは、断られるまでの処理です。"}
          理由は「元のエラーを見る」で確かめられます。
        </Text>
        <ErrorDetail text={failure.reason} />
      </Stack>
    </Alert>
  );
}
