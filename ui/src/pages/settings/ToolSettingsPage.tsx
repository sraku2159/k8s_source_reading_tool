import { Button, Stack, Text, Title } from "@mantine/core";
import { useCallback } from "react";
import { useApi } from "../../api/ApiProvider";
import { TraceRetentionSource } from "../../gen/ui/v1/settings_pb";
import { readNotice } from "../../api/failure";
import { useLastLoaded, useReloadable } from "../../api/loadable";
import { FailureAlert } from "../../ui/FailureAlert";
import { Loading } from "../../ui/Loading";
import { GitHubTokenSection } from "./GitHubTokenSection";
import { NumberSettingSections } from "./NumberSettingSections";
import { RetentionSection } from "./RetentionSection";

const readFailure = (err: unknown) => readNotice("ツールの設定", err);

/** ツール全体の設定のページ（docs/decisions/0040-tool-settings.md）。コンポーネントの設定値は、コンポーネントのページにある。 */
export function ToolSettingsPage() {
  const { toolSettings } = useApi();
  const fetch = useCallback((signal: AbortSignal) => toolSettings.getToolSettings({}, { signal }), [toolSettings]);
  const { value, reload } = useReloadable(fetch, readFailure);
  // 変えたあとの読み直しに失敗しても、変えた結果の知らせを消さないように、前に読んだ値で表示を続ける。
  const settings = useLastLoaded(value);
  return (
    <Stack component="section" gap="lg">
      <Stack gap={4}>
        <Title order={1} size="h2">
          ツールの設定
        </Title>
        <Text size="sm" c="dimmed">
          このツール全体の設定です。変えるのに、ツールやクラスタの起動し直しは要りません。変えた値をいつから使うかは、設定ごとに書いてあります。ツールを起動し直しても残ります。kube-apiserver
          などのコンポーネントの設定値は、全体図でコンポーネントを開いて変えます。
        </Text>
      </Stack>
      {value.state === "loading" ? <Loading>設定を読んでいます</Loading> : null}
      {value.state === "failed" ? (
        <Stack gap="xs" align="flex-start">
          <FailureAlert failure={value.failure} />
          {settings ? <Text size="sm">下に表示しているのは、前に読んだ設定です。</Text> : null}
          <Button variant="default" onClick={reload}>
            設定を読み直す
          </Button>
        </Stack>
      ) : null}
      {settings?.traceRetention ? <RetentionSection setting={settings.traceRetention} onChanged={reload} /> : null}
      {settings?.githubToken ? <GitHubTokenSection setting={settings.githubToken} onChanged={reload} /> : null}
      {settings ? (
        <NumberSettingSections
          settings={settings.numbers}
          problem={settings.numbersProblem}
          daysFixed={settings.traceRetention?.source === TraceRetentionSource.OPTION}
          onChanged={reload}
        />
      ) : null}
    </Stack>
  );
}
