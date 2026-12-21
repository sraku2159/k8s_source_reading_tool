import { Anchor, Checkbox, Group, Stack, Table, Text, Title } from "@mantine/core";
import { useState } from "react";
import { useParams } from "react-router";
import type { FeatureGateSetting, GetComponentSettingsResponse } from "../../gen/ui/v1/ui_pb";
import { useApi } from "../../api/ApiProvider";
import { EmptyState } from "../../ui/EmptyState";
import { definitionFound, type DefinitionLookup } from "../explain/explain";
import { ExplainPanel } from "../explain/ExplainPanel";
import { usageQuery } from "../explain/usage";
import { FactList } from "../submit/FactList";
import {
  DetailButton,
  DetailModal,
  FilterEmpty,
  LoadedCell,
  LoadedValue,
  NotRunningNote,
  RebuildControls,
  SettingsFilterBar,
  SettingsLoad,
  SettingsTable,
} from "./SettingsParts";
import { countEdits, enabledLabel, gateEnabled, gatePending, kepLabel, mergeSettings } from "./settings";
import { emptyReason, filterGates, initialFilter, type SettingsFilter } from "./settingsFilter";
import { useComponentSettings, type ComponentSettings } from "./useComponentSettings";
import { useDetail } from "./useDetail";
import { useRebuild, type Rebuild } from "./useRebuild";

/**
 * コンポーネントの feature gate の一覧。有効かどうか、参照先でのデフォルト値、ステージ、起動時に読んだ値、KEP を
 * 並べ、有効かどうかを変えてビルドし直す。最初はデフォルトから変えたものだけを出し、名前を押すと説明（概要に詳しい
 * 内容、定義）をモーダルで出す。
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
  const [filter, setFilter] = useState<SettingsFilter>(initialFilter);
  const change = (patch: Partial<SettingsFilter>) => setFilter((f) => ({ ...f, ...patch }));
  const detail = useDetail();
  const { component = "" } = useParams();
  const { sources } = useApi();
  if (res.featureGates.length === 0) {
    return <EmptyState>このコンポーネントには feature gate がありません。</EmptyState>;
  }
  const filtered = filterGates(res.featureGates, settings.edits, filter);
  const empty = emptyReason(filtered, filter);
  const selected = res.featureGates.find((g) => g.name === detail.name);
  return (
    <>
      <NotRunningNote running={res.running} />
      <Text size="sm" c="dimmed">
        名前を押すと、詳しい内容を読めます。
      </Text>
      <RebuildControls
        rebuild={rebuild}
        count={countEdits(res, settings.edits)}
        onRebuild={() => rebuild.rebuild(mergeSettings(res, settings.edits))}
      />
      <SettingsFilterBar
        filter={filter}
        filtered={filtered}
        placeholder="名前か KEP の題名の一部で絞り込む"
        onChange={change}
      />
      {empty ? (
        <FilterEmpty reason={empty} query={filter.query} onShowAll={() => change({ changedOnly: false })} />
      ) : (
        <GatesTable gates={filtered.shown} running={res.running} settings={settings} onOpen={detail.open} />
      )}
      <DetailModal opened={detail.opened && selected !== undefined} title={selected?.name ?? ""} onClose={detail.close}>
        {selected ? (
          <ExplainPanel
            label={`${selected.name} の説明`}
            overview={<GateDetail gate={selected} running={res.running} settings={settings} />}
            definition={gateDefinition(component, selected)}
            related={{
              key: `${component}/${selected.name}`,
              component,
              subject: { type: "featureGate", name: selected.name },
              find: (signal) =>
                sources.findNameReferences(
                  { subject: { case: "featureGate", value: { component, name: selected.name } } },
                  { signal },
                ),
            }}
            usage={usageQuery(sources, `${component}/${selected.name}`, "kube-apiserver", {
              case: "featureGate",
              value: { component, name: selected.name },
            })}
          />
        ) : null}
      </DetailModal>
    </>
  );
}

function GatesTable({
  gates,
  running,
  settings,
  onOpen,
}: {
  gates: readonly FeatureGateSetting[];
  running: boolean;
  settings: ComponentSettings;
  onOpen: (name: string) => void;
}) {
  return (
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
        {gates.map((g) => (
          <GateRow key={g.name} gate={g} running={running} settings={settings} onOpen={() => onOpen(g.name)} />
        ))}
      </Table.Tbody>
    </SettingsTable>
  );
}

/** feature gate の表の列の幅（名前、有効、デフォルト値、ステージ、起動時に読んだ値、KEP）。 */
const gateColumns = ["30%", "14%", "11%", "10%", "15%", "20%"] as const;

function GateRow({
  gate,
  running,
  settings,
  onOpen,
}: {
  gate: FeatureGateSetting;
  running: boolean;
  settings: ComponentSettings;
  onOpen: () => void;
}) {
  return (
    <Table.Tr>
      <Table.Th scope="row" ff="monospace" fw={500}>
        <DetailButton onClick={onOpen}>{gate.name}</DetailButton>
      </Table.Th>
      <Table.Td>
        <Group gap={6} wrap="nowrap">
          <Checkbox
            size="xs"
            aria-label={`${gate.name} を有効にする`}
            checked={gateChecked(gate, settings)}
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
      <LoadedCell running={running} loaded={loadedLabel(gate)} pending={gatePending(gate)} />
      <Table.Td>{gate.kep ? <KepLink kep={gate.kep} /> : null}</Table.Td>
    </Table.Tr>
  );
}

/** 有効にするかの入力の状態。画面で変えていればその値、変えていなければ今の指定。 */
function gateChecked(gate: FeatureGateSetting, settings: ComponentSettings): boolean {
  return Object.hasOwn(settings.edits.featureGates, gate.name)
    ? settings.edits.featureGates[gate.name]
    : gateEnabled(gate);
}

/** 起動時に読んだ値の表示名。分からなければ undefined。 */
function loadedLabel(gate: FeatureGateSetting): string | undefined {
  return gate.loaded === undefined ? undefined : enabledLabel(gate.loaded);
}

/** モーダルに出す、1つの feature gate の詳しい内容と、有効にするかの入力（表の行の入力と同じ値を変える）。 */
function GateDetail({
  gate,
  running,
  settings,
}: {
  gate: FeatureGateSetting;
  running: boolean;
  settings: ComponentSettings;
}) {
  return (
    <>
      <FactList
        facts={[
          {
            label: "最後のビルドで指定した値",
            value:
              gate.enabled === undefined ? "指定していません（デフォルト値で動きます）" : enabledLabel(gate.enabled),
          },
          { label: "デフォルト値", value: enabledLabel(gate.default) },
          { label: "ステージ", value: gate.stage || "—" },
          {
            label: "起動時に読んだ値",
            value: <LoadedValue running={running} loaded={loadedLabel(gate)} pending={gatePending(gate)} />,
          },
          { label: "KEP", value: gate.kep ? <KepLink kep={gate.kep} /> : "—" },
        ]}
      />
      <Checkbox
        label="有効にする"
        description={
          gate.lockToDefault
            ? "デフォルト値に固定されているので、変えられません。"
            : "変えた値は、ビルドし直すと反映されます。"
        }
        checked={gateChecked(gate, settings)}
        disabled={gate.lockToDefault}
        onChange={(e) => settings.editGate(gate.name, e.currentTarget.checked)}
      />
    </>
  );
}

/** feature gate の定義の位置。設定値の一覧が一緒に返す（参照先で見つからなければ持たない）。 */
function gateDefinition(component: string, gate: FeatureGateSetting): DefinitionLookup {
  return definitionFound(component, [gate.definition]);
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
