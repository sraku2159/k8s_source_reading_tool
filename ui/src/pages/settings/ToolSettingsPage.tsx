import { Stack, Text, Title } from "@mantine/core";
import { useCallback } from "react";
import { useApi } from "../../api/ApiProvider";
import { readNotice } from "../../api/failure";
import { useReloadable } from "../../api/loadable";
import { FailureAlert } from "../../ui/FailureAlert";
import { Loading } from "../../ui/Loading";
import { RetentionSection } from "./RetentionSection";

const readFailure = (err: unknown) => readNotice("ツールの設定", err);

/** ツール全体の設定のページ（docs/decisions/0040-tool-settings.md）。コンポーネントの設定値は、コンポーネントのページにある。 */
export function ToolSettingsPage() {
  const { toolSettings } = useApi();
  const fetch = useCallback((signal: AbortSignal) => toolSettings.getToolSettings({}, { signal }), [toolSettings]);
  const { value, reload } = useReloadable(fetch, readFailure);
  return (
    <Stack component="section" gap="lg">
      <Stack gap={4}>
        <Title order={1} size="h2">
          ツールの設定
        </Title>
        <Text size="sm" c="dimmed">
          このツール全体の設定です。変えるとすぐに効き、ツールを起動し直しても残ります。kube-apiserver
          などの設定値は、全体図からコンポーネントを開いて変えます。
        </Text>
      </Stack>
      {value.state === "loading" ? <Loading>設定を読んでいます</Loading> : null}
      {value.state === "failed" ? <FailureAlert failure={value.failure} /> : null}
      {value.state === "loaded" && value.traceRetention ? (
        <RetentionSection setting={value.traceRetention} onChanged={reload} />
      ) : null}
    </Stack>
  );
}
