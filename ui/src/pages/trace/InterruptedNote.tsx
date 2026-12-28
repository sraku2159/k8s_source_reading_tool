import { Alert, Text } from "@mantine/core";
import type { Result } from "../../gen/trace/v1/trace_pb";

/**
 * 記録が途中で終わったトレースに、何が残っていないかを出す。終わった時刻のない結果は、書き足せない古い形式のトレースのもので、
 * 関連付けも計算していない（internal/adapter/tracestore/file）。
 *
 * 関数の入口で取ったスナップショットの一覧は、記録を終えるまでバックエンドのメモリにだけある。endKnown は、いまのバックエンドが
 * 記録を終えたと分かっていること。そのときと、一覧があるときは、残っているので何も言わない。どちらでもなければ、取っていないのか、
 * バックエンドが止まって失ったのかは分からない。
 */
export function InterruptedNote({
  result,
  endKnown,
}: {
  result: Pick<Result, "finishedAt" | "captures" | "captureSkips">;
  endKnown: boolean;
}) {
  const capturesKept = endKnown || result.captures.length > 0 || result.captureSkips.length > 0;
  return (
    <Alert color="warning" title="この記録は途中で終わっています">
      <Text size="sm">
        記録を終える前に、このツールのバックエンドが止まったか、トレースを保存できなくなりました。
        {result.finishedAt === undefined
          ? "それまでに保存したステップを出しています。古い形式で保存したトレースなので、ステップの関連付けはありません。"
          : "それまでに保存したステップと、その関連付けを出しています。"}
        そのあとの処理は残っていません。
        {capturesKept
          ? null
          : "バックエンドが止まったときは、関数の入口で取ったスナップショットがあっても、どれを取ったかの一覧は残りません。"}
      </Text>
    </Alert>
  );
}

/** 記録は終わったのに、結果を保存し終えていないトレースに、何が起きていて、このあとどうなるかを出す。 */
export function LeftUnfinishedNote() {
  return (
    <Alert color="warning" title="記録は終わりましたが、トレースを保存し終えていません">
      <Text size="sm">
        ディスクの空きがないなどで、最後の保存に失敗しています。それまでに保存したステップを出していて、ステップの関連付けはまだありません。バックエンドは、次の記録を始めるときと、記録していないあいだの30秒ごとに、もう一度保存します。保存できると、このページも新しくなります。
      </Text>
    </Alert>
  );
}
