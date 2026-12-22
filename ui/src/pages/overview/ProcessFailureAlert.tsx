import { Alert, Anchor, Code, Stack, Text } from "@mantine/core";
import { Link } from "react-router";
import type { LaunchArgs, ProcessFailure } from "../../gen/ui/v1/ui_pb";
import { componentPagePath } from "../component/componentPageLinks";
import { describeLogError } from "../component/logLines";
import { useLogs } from "../component/useLogs";
import { describeFailure, describeKind, failureKind } from "./processFailure";

/** 失敗と一緒に出す、最後のログの行の数。 */
const lastLines = 8;

/**
 * コンポーネント name のプロセスの失敗。終了コード、失敗の種類、理由、最後のログの数行と、実行のログのページへのリンクを出す。
 * launchArgs は、最後の起動での起動オプションの渡し方（失敗の種類を分けるのに使う）。
 */
export function ProcessFailureAlert({
  name,
  failure,
  launchArgs,
}: {
  name: string;
  failure: ProcessFailure;
  launchArgs?: LaunchArgs;
}) {
  const { heading, detail } = describeFailure(failure);
  const kind = describeKind(name, failureKind(failure, launchArgs));
  return (
    <Alert color="danger" title={heading}>
      <Stack gap="xs">
        <Text size="sm">{detail}</Text>
        <Text size="sm" aria-label="失敗の種類">
          <strong>{kind.label}。</strong>
          {kind.note}
        </Text>
        {failure.reason === "" ? null : (
          <Text size="sm">
            理由: <Code style={{ overflowWrap: "anywhere" }}>{failure.reason}</Code>
          </Text>
        )}
        <LastLog key={name} name={name} />
        <Anchor component={Link} to={componentPagePath(name, "logs")} size="sm">
          実行のログを見る
        </Anchor>
      </Stack>
    </Alert>
  );
}

/** name の実行のログの、最後の lastLines 行。出しているあいだに届いた行で更新する。 */
function LastLog({ name }: { name: string }) {
  const logs = useLogs(name, "run");
  const shown = logs.lines.slice(-lastLines);
  return (
    <Stack component="section" gap={4} aria-label="最後のログ">
      <Text size="sm" fw={600}>
        最後のログ（新しい {lastLines} 行まで）
      </Text>
      {logs.error ? <Text size="sm">{describeLogError(name, logs.error)}</Text> : null}
      {shown.length > 0 ? (
        <Code block style={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}>
          {shown.map((line) => line.text).join("\n")}
        </Code>
      ) : logs.error ? null : (
        <Text size="sm" c="dimmed">
          {logs.opened ? "まだログがありません。" : "ログを取得中"}
        </Text>
      )}
    </Stack>
  );
}
