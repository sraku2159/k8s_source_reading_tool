import { Code, Table, Text, TextInput } from "@mantine/core";
import { useParams } from "react-router";
import { useApi } from "../api/ApiProvider";
import type { FlagSetting } from "../gen/ui/v1/ui_pb";
import {
  DetailButton,
  DetailModal,
  LoadedCell,
  LoadedValue,
  NotRunningNote,
  SettingsTable,
} from "./component/SettingsParts";
import { LongPausePanel, longPauseRows } from "./component/LongPausePanel";
import { flagInputError } from "./component/flagInput";
import { flagPending, flagText, groupBySection } from "./component/settings";
import { filterFlags } from "./component/settingsFilter";
import type { ComponentSettings } from "./component/useComponentSettings";
import { useDetail } from "./component/useDetail";
import { useSettingsFilter } from "./component/useSettingsFilter";
import { ExplainPanel } from "./explain/ExplainPanel";
import { usageQuery } from "./explain/usage";
import { useDefinition } from "./explain/useDefinition";
import { FactList } from "../ui/FactList";
import { SettingsList, SettingsPage, type LoadedSettings } from "./component/SettingsList";

/**
 * コンポーネントの設定値の一覧。値、デフォルト値、説明（参照先の --help のまま）、起動時に読んだ値を並べ、
 * 値を変えてビルドし直す。最初はデフォルトから変えたものだけを出し、名前を押すと説明（概要に説明の全文、定義）を
 * モーダルで出す。
 */
export function ComponentSettingsPage() {
  const { component = "" } = useParams();
  return (
    <SettingsPage
      component={component}
      title="設定値"
      hint="値を空にすると、デフォルト値に戻ります。名前を押すと、説明の全文を読めます。"
    >
      {(loaded) => <FlagsView loaded={loaded} />}
    </SettingsPage>
  );
}

function FlagsView({ loaded }: { loaded: LoadedSettings }) {
  const { res, settings } = loaded;
  const filtering = useSettingsFilter();
  const detail = useDetail();
  const selected = res.flags.find((f) => f.name === detail.name);
  const longPause = longPauseRows(res.longPauseFlags, res.flags);
  return (
    <>
      <NotRunningNote running={res.running} />
      <LongPausePanel rows={longPause} onApply={() => longPause.forEach((r) => settings.editFlag(r.name, r.input))} />
      <SettingsList
        loaded={loaded}
        filtering={filtering}
        placeholder="名前か説明の一部で絞り込む（例: --v、log）"
        select={(filter) => filterFlags(res.flags, settings.edits, filter)}
      >
        {(flags) => <FlagsTable flags={flags} running={res.running} settings={settings} onOpen={detail.open} />}
      </SettingsList>
      <DetailModal
        opened={detail.opened && selected !== undefined}
        title={selected ? `--${selected.name}` : ""}
        onClose={detail.close}
      >
        {selected ? <FlagExplanation flag={selected} running={res.running} settings={settings} /> : null}
      </DetailModal>
    </>
  );
}

function FlagsTable({
  flags,
  running,
  settings,
  onOpen,
}: {
  flags: readonly FlagSetting[];
  running: boolean;
  settings: ComponentSettings;
  onOpen: (name: string) => void;
}) {
  return (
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
      {groupBySection(flags).map((group, i) => (
        <Table.Tbody key={`${i}-${group.section}`}>
          {group.section ? (
            <Table.Tr>
              <Table.Th scope="colgroup" colSpan={5} bg="var(--mantine-color-default-hover)">
                {group.section}
              </Table.Th>
            </Table.Tr>
          ) : null}
          {group.flags.map((f) => (
            <FlagRow key={f.name} flag={f} running={running} settings={settings} onOpen={() => onOpen(f.name)} />
          ))}
        </Table.Tbody>
      ))}
    </SettingsTable>
  );
}

/** 設定値の表の列の幅（名前、値、デフォルト値、起動時に読んだ値、説明）。 */
const flagColumns = ["22%", "18%", "16%", "14%", "30%"] as const;

function FlagRow({
  flag,
  running,
  settings,
  onOpen,
}: {
  flag: FlagSetting;
  running: boolean;
  settings: ComponentSettings;
  onOpen: () => void;
}) {
  return (
    <Table.Tr>
      <Table.Th scope="row">
        <DetailButton onClick={onOpen}>
          <Code>--{flag.name}</Code>
        </DetailButton>{" "}
        <Text component="span" size="xs" c="dimmed">
          {flag.type}
        </Text>
      </Table.Th>
      <Table.Td>
        <TextInput
          size="xs"
          aria-label={`--${flag.name} の値`}
          value={flagInputText(flag, settings)}
          placeholder={flag.default}
          error={flagInputError(flag.type, flagInputText(flag, settings))}
          onChange={(e) => settings.editFlag(flag.name, e.currentTarget.value)}
        />
        {flag.value !== undefined && flag.value === flag.default ? (
          <Text size="xs" c="dimmed">
            デフォルト値と同じ値を、起動オプションとして渡しています。空にしてビルドし直すと、渡さなくなります。
          </Text>
        ) : null}
      </Table.Td>
      <Table.Td ff="monospace" fz="xs">
        {flag.default}
      </Table.Td>
      <LoadedCell running={running} loaded={flag.loaded} pending={flagPending(flag)} />
      <Table.Td>
        {/* 長い説明は2行で切る。全文は、名前を押して開くモーダルで読む。 */}
        <Text size="xs" lineClamp={2}>
          {flag.description}
        </Text>
      </Table.Td>
    </Table.Tr>
  );
}

/** 設定値の入力に出す文字列。画面で変えていればその値、変えていなければ最後のビルドで指定した値。 */
function flagInputText(flag: FlagSetting, settings: ComponentSettings): string {
  return Object.hasOwn(settings.edits.flags, flag.name) ? settings.edits.flags[flag.name] : flagText(flag);
}

/** モーダルに出す、1つの設定値の説明。概要は説明の全文と値、定義は参照先のソースで起動オプションを定義した箇所。 */
function FlagExplanation({
  flag,
  running,
  settings,
}: {
  flag: FlagSetting;
  running: boolean;
  settings: ComponentSettings;
}) {
  const { component = "" } = useParams();
  const { sources } = useApi();
  const definition = useDefinition(`${component}/${flag.name}`, component, (signal) =>
    sources.findFlagDefinition({ component, name: flag.name }, { signal }),
  );
  return (
    <ExplainPanel
      label={`--${flag.name} の説明`}
      overview={<FlagDetail flag={flag} running={running} settings={settings} />}
      definition={definition}
      related={{
        key: `${component}/${flag.name}`,
        component,
        subject: { type: "flag", name: flag.name },
        find: (signal) =>
          sources.findNameReferences({ subject: { case: "flag", value: { component, name: flag.name } } }, { signal }),
      }}
      usage={usageQuery(sources, `${component}/${flag.name}`, component, {
        case: "flag",
        value: { component, name: flag.name },
      })}
    />
  );
}

/** モーダルに出す、1つの設定値の詳しい内容と、値を変える入力（表の行の入力と同じ値を変える）。 */
function FlagDetail({ flag, running, settings }: { flag: FlagSetting; running: boolean; settings: ComponentSettings }) {
  return (
    <>
      <Text size="sm" style={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}>
        {flag.description || "説明はありません。"}
      </Text>
      <FactList
        facts={[
          { label: "型", value: flag.type || "—" },
          { label: "--help の見出し", value: flag.section || "—" },
          { label: "デフォルト値", value: flag.default === "" ? "（空）" : <Code>{flag.default}</Code> },
          {
            label: "最後のビルドで指定した値",
            value: flag.value === undefined ? "指定していません（デフォルト値で動きます）" : <Code>{flag.value}</Code>,
          },
          {
            label: "起動時に読んだ値",
            value: <LoadedValue running={running} loaded={flag.loaded} pending={flagPending(flag)} />,
          },
        ]}
      />
      <TextInput
        label="値を変える"
        description="空にすると、デフォルト値に戻ります。変えた値は、ビルドし直すと反映されます。"
        value={flagInputText(flag, settings)}
        placeholder={flag.default}
        error={flagInputError(flag.type, flagInputText(flag, settings))}
        onChange={(e) => settings.editFlag(flag.name, e.currentTarget.value)}
        data-autofocus
      />
    </>
  );
}
