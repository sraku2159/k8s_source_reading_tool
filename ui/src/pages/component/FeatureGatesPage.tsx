import { Anchor, Checkbox, Group, Stack, Table, Text, Title } from "@mantine/core";
import { useParams } from "react-router";
import type { FeatureGateSetting, GetComponentSettingsResponse } from "../../gen/ui/v1/ui_pb";
import { LoadedCell, NotRunningNote, RebuildControls, SettingsLoad, SettingsTable } from "./SettingsParts";
import { countEdits, enabledLabel, gateEnabled, gatePending, kepLabel, mergeSettings } from "./settings";
import { useComponentSettings, type ComponentSettings } from "./useComponentSettings";
import { useRebuild, type Rebuild } from "./useRebuild";

/**
 * コンポーネントの feature gate の一覧。有効かどうか、参照先でのデフォルト値、段階、起動時に読んだ値、KEP を
 * 並べ、有効かどうかを変えてビルドし直す。
 */
export function FeatureGatesPage() {
  const { component = "" } = useParams();
  const settings = useComponentSettings(component);
  const rebuild = useRebuild(component);
  return (
    <Stack component="section" aria-label="feature gate" gap="sm">
      <Title order={2} size="h3">
        feature gate
      </Title>
      <SettingsLoad settings={settings}>
        {(res) => <GatesView res={res} settings={settings} rebuild={rebuild} />}
      </SettingsLoad>
    </Stack>
  );
}

function GatesView({
  res,
  settings,
  rebuild,
}: {
  res: GetComponentSettingsResponse;
  settings: ComponentSettings;
  rebuild: Rebuild;
}) {
  if (res.featureGates.length === 0) {
    return <Text size="sm">このコンポーネントには feature gate がありません。</Text>;
  }
  return (
    <>
      <NotRunningNote running={res.running} />
      <RebuildControls
        rebuild={rebuild}
        count={countEdits(res, settings.edits)}
        onRebuild={() => rebuild.rebuild(mergeSettings(res, settings.edits))}
      />
      <SettingsTable minWidth={760} columns={gateColumns}>
        <Table.Thead>
          <Table.Tr>
            <Table.Th scope="col">名前</Table.Th>
            <Table.Th scope="col">有効</Table.Th>
            <Table.Th scope="col">デフォルト値</Table.Th>
            <Table.Th scope="col">ステージ</Table.Th>
            <Table.Th scope="col">起動時に読んだ値</Table.Th>
            <Table.Th scope="col">KEP</Table.Th>
          </Table.Tr>
        </Table.Thead>
        <Table.Tbody>
          {res.featureGates.map((g) => (
            <GateRow key={g.name} gate={g} running={res.running} settings={settings} />
          ))}
        </Table.Tbody>
      </SettingsTable>
    </>
  );
}

/** feature gate の表の列の幅（名前、有効、デフォルト値、ステージ、起動時に読んだ値、KEP）。 */
const gateColumns = ["30%", "14%", "11%", "10%", "15%", "20%"] as const;

function GateRow({
  gate,
  running,
  settings,
}: {
  gate: FeatureGateSetting;
  running: boolean;
  settings: ComponentSettings;
}) {
  const enabled = Object.hasOwn(settings.edits.featureGates, gate.name)
    ? settings.edits.featureGates[gate.name]
    : gateEnabled(gate);
  return (
    <Table.Tr>
      <Table.Th scope="row" ff="monospace" fw={500}>
        {gate.name}
      </Table.Th>
      <Table.Td>
        <Group gap={6} wrap="nowrap">
          <Checkbox
            size="xs"
            aria-label={`${gate.name} を有効にする`}
            checked={enabled}
            disabled={gate.lockToDefault}
            onChange={(e) => settings.editGate(gate.name, e.currentTarget.checked)}
          />
          {gate.lockToDefault ? (
            <Text component="span" size="xs" c="dimmed">
              （デフォルト値に固定）
            </Text>
          ) : null}
        </Group>
      </Table.Td>
      <Table.Td>{enabledLabel(gate.default)}</Table.Td>
      <Table.Td>{gate.stage}</Table.Td>
      <LoadedCell
        running={running}
        loaded={gate.loaded === undefined ? undefined : enabledLabel(gate.loaded)}
        pending={gatePending(gate)}
      />
      <Table.Td>{gate.kep ? <KepLink kep={gate.kep} /> : null}</Table.Td>
    </Table.Tr>
  );
}

function KepLink({ kep }: { kep: NonNullable<FeatureGateSetting["kep"]> }) {
  const label = kepLabel(kep);
  return kep.url ? (
    <Anchor href={kep.url} target="_blank" rel="noreferrer" size="sm">
      {label}
    </Anchor>
  ) : (
    <>{label}</>
  );
}
