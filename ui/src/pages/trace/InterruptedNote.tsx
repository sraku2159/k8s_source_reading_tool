import { Alert, Text } from "@mantine/core";

/** 記録が途中で終わったトレースに、何が残っていないかを出す。 */
export function InterruptedNote() {
  return (
    <Alert color="warning" title="この記録は途中で終わっています">
      <Text size="sm">
        記録を終える前に、このツールのバックエンドが止まったか、トレースを保存できなくなりました。それまでに保存したステップと、その関連付けを出しています。そのあとの処理と、関数の入口で取ったスナップショットの一覧は残っていません。
      </Text>
    </Alert>
  );
}
