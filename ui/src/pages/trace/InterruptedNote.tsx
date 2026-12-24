import { Alert, Text } from "@mantine/core";
import type { Result } from "../../gen/trace/v1/trace_pb";

/**
 * 記録が途中で終わったトレースに、何が残っていないかを出す。終わった時刻のない結果は、書き足せない古い形式のトレースのもので、
 * 関連付けも計算していない（internal/adapter/tracestore/file）。
 */
export function InterruptedNote({ result }: { result: Pick<Result, "finishedAt"> }) {
  return (
    <Alert color="warning" title="この記録は途中で終わっています">
      <Text size="sm">
        記録を終える前に、このツールのバックエンドが止まったか、トレースを保存できなくなりました。
        {result.finishedAt === undefined
          ? "それまでに保存したステップを出しています。古い形式で保存したトレースなので、ステップの関連付けはありません。"
          : "それまでに保存したステップと、その関連付けを出しています。"}
        そのあとの処理と、関数の入口で取ったスナップショットの一覧は残っていません。
      </Text>
    </Alert>
  );
}
