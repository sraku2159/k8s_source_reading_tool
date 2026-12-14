import { Code, Stack, Table, Text, TextInput, Title } from "@mantine/core";
import { useParams } from "react-router";
import type { FlagSetting, GetComponentSettingsResponse } from "../gen/ui/v1/ui_pb";
import { LoadedCell, NotRunningNote, RebuildControls, SettingsLoad, SettingsTable } from "./component/SettingsParts";
import { countEdits, flagPending, flagText, groupBySection, mergeSettings } from "./component/settings";
import { useComponentSettings, type ComponentSettings } from "./component/useComponentSettings";
import { useRebuild, type Rebuild } from "./component/useRebuild";

/**
 * コンポーネントの設定値の一覧。値、デフォルト値、説明（参照先の --help のまま）、起動時に読んだ値を並べ、
 * 値を変えてビルドし直す。
 */
export function ComponentSettingsPage() {
  const { component = "" } = useParams();
  const settings = useComponentSettings(component);
  const rebuild = useRebuild(component);
  return (
    <Stack component="section" aria-label="設定値" gap="sm">
      <Title order={2} size="h3">
        設定値
      </Title>
      <SettingsLoad settings={settings}>
        {(res) => <FlagsView res={res} settings={settings} rebuild={rebuild} />}
      </SettingsLoad>
    </Stack>
  );
}

function FlagsView({
  res,
  settings,
  rebuild,
}: {
  res: GetComponentSettingsResponse;
  settings: ComponentSettings;
  rebuild: Rebuild;
}) {
  return (
    <>
      <NotRunningNote running={res.running} />
      <Text size="sm" c="dimmed">
        値を空にすると、デフォルト値に戻ります。
      </Text>
      <RebuildControls
        rebuild={rebuild}
        count={countEdits(res, settings.edits)}
        onRebuild={() => rebuild.rebuild(mergeSettings(res, settings.edits))}
      />
      <SettingsTable minWidth={1040} columns={flagColumns}>
        <Table.Thead>
          <Table.Tr>
            <Table.Th scope="col">名前</Table.Th>
            <Table.Th scope="col">値</Table.Th>
            <Table.Th scope="col">デフォルト値</Table.Th>
            <Table.Th scope="col">起動時に読んだ値</Table.Th>
            <Table.Th scope="col">説明</Table.Th>
          </Table.Tr>
        </Table.Thead>
        {groupBySection(res.flags).map((group, i) => (
          <Table.Tbody key={`${i}-${group.section}`}>
            {group.section ? (
              <Table.Tr>
                <Table.Th scope="colgroup" colSpan={5} bg="var(--mantine-color-default-hover)">
                  {group.section}
                </Table.Th>
              </Table.Tr>
            ) : null}
            {group.flags.map((f) => (
              <FlagRow key={f.name} flag={f} running={res.running} settings={settings} />
            ))}
          </Table.Tbody>
        ))}
      </SettingsTable>
    </>
  );
}

/** 設定値の表の列の幅（名前、値、デフォルト値、起動時に読んだ値、説明）。 */
const flagColumns = ["22%", "18%", "16%", "14%", "30%"] as const;

function FlagRow({ flag, running, settings }: { flag: FlagSetting; running: boolean; settings: ComponentSettings }) {
  const text = Object.hasOwn(settings.edits.flags, flag.name) ? settings.edits.flags[flag.name] : flagText(flag);
  return (
    <Table.Tr>
      <Table.Th scope="row">
        <Code>--{flag.name}</Code>{" "}
        <Text component="span" size="xs" c="dimmed">
          {flag.type}
        </Text>
      </Table.Th>
      <Table.Td>
        <TextInput
          size="xs"
          aria-label={`--${flag.name} の値`}
          value={text}
          placeholder={flag.default}
          onChange={(e) => settings.editFlag(flag.name, e.currentTarget.value)}
        />
      </Table.Td>
      <Table.Td ff="monospace" fz="xs">
        {flag.default}
      </Table.Td>
      <LoadedCell running={running} loaded={flag.loaded} pending={flagPending(flag)} />
      <Table.Td>
        <Text size="xs">{flag.description}</Text>
      </Table.Td>
    </Table.Tr>
  );
}
