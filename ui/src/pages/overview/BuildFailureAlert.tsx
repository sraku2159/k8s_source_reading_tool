import { Alert, Anchor, Code, Stack, Text } from "@mantine/core";
import { Link } from "react-router";
import { componentPagePath } from "../component/componentPageLinks";
import { describeLogError } from "../component/logLines";
import { useLogs } from "../component/useLogs";
import { lastRun } from "./causeLines";

/** 失敗と一緒に出す、ビルドのログの最後の行の数。 */
const lastLines = 8;

/**
 * コンポーネント name のビルドの失敗。error は原因の要約（「exit status 1」だけのことが多い）なので、最後のビルドのログの終わりの
 * 数行も出す（#971）。ログを読み続けるので、使う側は name ごとに key を変える（useLogs）。
 */
export function BuildFailureAlert({ name, error }: { name: string; error: string }) {
  const logs = useLogs(name, "build");
  const shown = lastRun(logs.lines).slice(-lastLines);
  return (
    <Alert color="danger" aria-label="ビルドの失敗">
      <Stack gap="xs">
        <span>ビルドに失敗しました: {error}</span>
        {logs.error ? <Text size="sm">{describeLogError(name, logs.error)}</Text> : null}
        {shown.length > 0 ? (
          <Stack component="section" gap={4} aria-label="ビルドのログの最後の行">
            <Text size="sm" fw={600}>
              ビルドのログの最後の行（新しい {lastLines} 行まで）
            </Text>
            <Code block style={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}>
              {shown.map((line) => line.text).join("\n")}
            </Code>
          </Stack>
        ) : logs.error ? null : (
          <Text size="sm" c="dimmed">
            {logs.opened ? "このビルドが書いたログはありません。" : "ログを取得中"}
          </Text>
        )}
        <Anchor component={Link} to={`${componentPagePath(name, "logs")}?kind=build`} size="sm">
          ビルドのログを見る
        </Anchor>
      </Stack>
    </Alert>
  );
}
