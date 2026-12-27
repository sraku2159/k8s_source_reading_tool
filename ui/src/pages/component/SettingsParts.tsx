import { Alert, Anchor, Button, Group, Paper, Stack, Switch, Table, Text, TextInput } from "@mantine/core";
import type { ReactNode } from "react";
import type { GetComponentSettingsResponse } from "../../gen/ui/v1/ui_pb";
import { AppModal } from "../../ui/AppModal";
import { EmptyState } from "../../ui/EmptyState";
import { UnrecordedAlert } from "../../cluster/UnrecordedAlert";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { RunningOperationNote } from "../../cluster/RunningOperationNote";
import type { ComponentSettings } from "./useComponentSettings";
import { Loading } from "../../ui/Loading";
import type { EmptyReason, Filtered, SettingsFilter } from "./settingsFilter";
import { LeftOutOfRecordingNote } from "./LeftOutOfRecordingNote";
import { RecordRebuild } from "./RecordRebuild";
import type { RebuildCause } from "./settings";
import type { Rebuild } from "./useRebuild";
import { FailureAlert } from "../../ui/FailureAlert";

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
  const alert = settings.error ? <FailureAlert failure={settings.error} /> : null;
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

/** 失敗した手順の原因が、コンポーネントのページのどこに出るか（ComponentPage）。 */
const causePlaces: Record<RebuildCause, string> = {
  build: "原因は、このページの上の「ビルドに失敗しました」に出ます。",
  start: "原因は、このページの上の、プロセスの失敗の通知に出ます。",
  stop: "前のプロセスの停止が完了しません。理由と直し方は、このページの上に出ます。",
};

/** ビルドし直すボタンと、変えた値の数、受け取れない書き方の値の名前（invalid）、起動を最初から記録するかの入力、ビルドし直しの結果。 */
export function RebuildControls({
  rebuild,
  count,
  invalid,
  onRebuild,
}: {
  rebuild: Rebuild;
  count: number;
  invalid: readonly string[];
  onRebuild: () => void;
}) {
  return (
    <Paper withBorder p="sm" radius="sm">
      <Stack gap="xs">
        <Group gap="sm" justify="space-between" wrap="nowrap" align="center">
          <Text size="sm" aria-label="変えた値">
            {count > 0 ? `${count} 件の値を変えています。` : "最後のビルドの指定から変えた値はありません。"}
            {count > 0 ? "ほかの値は、最後のビルドの指定のままビルドし直します。" : "同じ値でビルドし直します。"}
            {rebuild.edit ? "読む画面で書き換えたバージョンも重ねたままビルドし直します。" : null}
          </Text>
          <Button
            leftSection={<Glyph icon={actionIcons.rebuild} />}
            onClick={onRebuild}
            disabled={rebuild.sending || rebuild.operation !== "" || invalid.length > 0}
            style={{ flex: "none" }}
          >
            ビルドし直す
          </Button>
        </Group>
        {invalid.length > 0 ? (
          <Alert color="warning" aria-label="受け取れない値">
            {invalid.map((name) => `--${name}`).join("、")}{" "}
            に、コンポーネントが受け取れない値が入っています。直すか空にするまで、ビルドし直せません。
          </Alert>
        ) : null}
        <RunningOperationNote operation={rebuild.operation} blocked="ビルドし直せません" />
        <LeftOutOfRecordingNote />
        <RecordRebuild choice={rebuild} disabled={rebuild.sending} />
        {rebuild.notice ? (
          <Text size="sm" role="status">
            {rebuild.notice}
          </Text>
        ) : null}
        {rebuild.error ? (
          <Alert color="danger" aria-label="ビルドし直しの失敗">
            {rebuild.error.text}
            {rebuild.cause ? causePlaces[rebuild.cause] : null}
            <ErrorDetail text={rebuild.error.detail} />
          </Alert>
        ) : null}
        <UnrecordedAlert unrecorded={rebuild.unrecorded} />
      </Stack>
    </Paper>
  );
}

/** 起動時に読んだ値と、それが指定と違うときの断り（色だけに頼らず文で示す）。 */
export function LoadedValue({ running, loaded, pending }: { running: boolean; loaded?: string; pending: boolean }) {
  return (
    <>
      {running && loaded !== undefined ? loaded : "—"}
      {pending ? (
        <Text component="strong" size="sm" fw={700} c="mismatch">
          （指定と違います。まだ反映されていません）
        </Text>
      ) : null}
    </>
  );
}

/** 表の「起動時に読んだ値」の列。 */
export function LoadedCell(props: { running: boolean; loaded?: string; pending: boolean }) {
  return (
    <Table.Td>
      <LoadedValue {...props} />
    </Table.Td>
  );
}

/**
 * 表の上の絞り込み。名前と説明の一部を入れる入力と、デフォルトから変えたものだけを出すかの切り替えと、
 * 出している数を並べる。onChange には、変えた項目だけを渡す。
 */
export function SettingsFilterBar({
  filter,
  filtered,
  placeholder,
  onChange,
}: {
  filter: SettingsFilter;
  filtered: Filtered<unknown>;
  placeholder: string;
  onChange: (patch: Partial<SettingsFilter>) => void;
}) {
  return (
    <Group gap="md" align="center" wrap="wrap">
      <TextInput
        aria-label="絞り込み"
        placeholder={placeholder}
        value={filter.query}
        onChange={(e) => onChange({ query: e.currentTarget.value })}
        style={{ flex: "1 1 260px", maxWidth: 440 }}
      />
      <Switch
        label="デフォルトから変えたものだけ"
        checked={filter.changedOnly}
        onChange={(e) => onChange({ changedOnly: e.currentTarget.checked })}
      />
      <Text size="sm" c="dimmed" aria-label="表示している件数">
        {filtered.total} 件中 {filtered.shown.length} 件
      </Text>
    </Group>
  );
}

/** 絞り込んだ結果が0件のときの断りと、すべてを出すボタン。 */
export function FilterEmpty({
  reason,
  query,
  onShowAll,
}: {
  reason: EmptyReason;
  query: string;
  onShowAll: () => void;
}) {
  const q = query.trim();
  const message = {
    "none-changed": "デフォルトから変えたものはありません。",
    "no-match-changed": `デフォルトから変えたものの中に、「${q}」を含むものはありません。`,
    "no-match": `「${q}」を含むものはありません。`,
  }[reason];
  return (
    <Paper withBorder radius="sm" p="md" aria-label="絞り込みの結果">
      <Stack gap="xs" align="flex-start">
        <EmptyState kind={reason === "none-changed" ? "none" : "no-match"}>{message}</EmptyState>
        {reason === "no-match" ? null : (
          <>
            <Text size="sm" c="dimmed">
              「デフォルトから変えたものだけ」をオフにすると、デフォルト値のままのものも表示します。
            </Text>
            <Button
              leftSection={<Glyph icon={actionIcons.showAll} size="small" />}
              variant="light"
              size="xs"
              onClick={onShowAll}
            >
              すべて表示する
            </Button>
          </>
        )}
      </Stack>
    </Paper>
  );
}

/** 表の行の名前。押すと、その項目の詳しい内容をモーダルで開く。 */
export function DetailButton({ onClick, children }: { onClick: () => void; children: ReactNode }) {
  return (
    <Anchor component="button" type="button" aria-haspopup="dialog" onClick={onClick} ta="left" fz="inherit">
      {children}
    </Anchor>
  );
}

/** 1つの設定値か feature gate の詳しい内容を出すモーダル。title は項目の名前で、モーダルの名前にもなる。 */
export function DetailModal({
  opened,
  title,
  onClose,
  children,
}: {
  opened: boolean;
  title: string;
  onClose: () => void;
  children: ReactNode;
}) {
  return (
    <AppModal opened={opened} title={title} onClose={onClose} monospaceTitle>
      {children}
    </AppModal>
  );
}

/**
 * 設定値と feature gate の表を、枠の中で縦と横に送れるようにして出す。行が多くてもページが縦に伸びないよう、
 * 枠の高さを画面の高さで切り、見出しの行は上に残す。columns は列ごとの幅（表の幅に対する割合など）で、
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
      <Table.ScrollContainer minWidth={minWidth} type="native" style={{ maxHeight: "65vh", overflowY: "auto" }}>
        <Table striped highlightOnHover stickyHeader layout="fixed" styles={{ th: cell, td: cell }}>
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
