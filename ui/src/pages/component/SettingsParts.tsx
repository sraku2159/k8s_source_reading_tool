import { Alert, Button, Group, Paper, Stack, Table, Text } from "@mantine/core";
import type { ReactNode } from "react";
import type { GetComponentSettingsResponse } from "../../gen/ui/v1/ui_pb";
import type { ComponentSettings } from "./useComponentSettings";
import { Loading } from "./Loading";
import type { Rebuild } from "./useRebuild";

/**
 * 設定値を読めたら children に渡して表示し、読めていなければ取得中か読めなかった理由を出す。読めたあとで
 * 取り直しに失敗したときは、前の一覧を残したまま理由を出す。
 */
export function SettingsLoad({
  settings,
  children,
}: {
  settings: ComponentSettings;
  children: (res: GetComponentSettingsResponse) => ReactNode;
}) {
  const alert = settings.error ? <Alert color="red">{settings.error}</Alert> : null;
  if (!settings.res) {
    return alert ?? <Loading>設定値を取得中</Loading>;
  }
  return (
    <>
      {alert}
      {children(settings.res)}
    </>
  );
}

/** 動いていないときの、起動時に読んだ値がないことの断り。 */
export function NotRunningNote({ running }: { running: boolean }) {
  return running ? null : (
    <Text size="sm" c="dimmed">
      コンポーネントが動いていないので、起動時に読んだ値はありません。
    </Text>
  );
}

/** ビルドし直すボタンと、変えた値の数、ビルドし直しの結果。 */
export function RebuildControls({
  rebuild,
  count,
  onRebuild,
}: {
  rebuild: Rebuild;
  count: number;
  onRebuild: () => void;
}) {
  return (
    <Paper withBorder p="sm" radius="sm">
      <Stack gap="xs">
        <Group gap="sm" justify="space-between" wrap="nowrap" align="center">
          <Text size="sm" aria-label="変えた値">
            {count > 0 ? `${count} 件の値を変えています。` : "値は変えていません。"}
            ほかの値は、最後のビルドの指定のままビルドし直します。
          </Text>
          <Button onClick={onRebuild} disabled={rebuild.sending} style={{ flex: "none" }}>
            ビルドし直す
          </Button>
        </Group>
        {rebuild.notice ? (
          <Text size="sm" role="status">
            {rebuild.notice}
          </Text>
        ) : null}
        {rebuild.error ? (
          <Alert color="red" aria-label="ビルドし直しの失敗">
            {rebuild.error}
          </Alert>
        ) : null}
      </Stack>
    </Paper>
  );
}

/** 起動時に読んだ値と、それが指定と違うときの断り（色だけに頼らず文で示す）。 */
export function LoadedCell({ running, loaded, pending }: { running: boolean; loaded?: string; pending: boolean }) {
  return (
    <Table.Td>
      {running && loaded !== undefined ? loaded : "—"}
      {pending ? (
        <Text component="strong" size="sm" fw={700} c="var(--mantine-color-orange-text)">
          （指定と違います。まだ反映されていません）
        </Text>
      ) : null}
    </Table.Td>
  );
}

/**
 * 設定値と feature gate の表を、枠の中で横に送れるようにして出す。columns は列ごとの幅（表の幅に対する割合など）で、
 * 列の幅を中身の長さで決めないようにする。中身で決めると、長い説明の列に押されてほかの列が1文字の幅まで狭くなる。
 * 長い値は、列の幅に収まらないときだけ単語の途中で折り返す。
 */
export function SettingsTable({
  minWidth,
  columns,
  children,
}: {
  minWidth: number;
  columns: readonly string[];
  children: ReactNode;
}) {
  const cell = { verticalAlign: "top", overflowWrap: "anywhere" } as const;
  return (
    <Paper withBorder radius="sm">
      <Table.ScrollContainer minWidth={minWidth} type="native">
        <Table striped highlightOnHover layout="fixed" styles={{ th: cell, td: cell }}>
          <colgroup>
            {columns.map((width, i) => (
              <col key={i} style={{ width }} />
            ))}
          </colgroup>
          {children}
        </Table>
      </Table.ScrollContainer>
    </Paper>
  );
}
