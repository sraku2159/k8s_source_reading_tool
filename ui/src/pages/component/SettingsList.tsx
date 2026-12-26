import { Group, Stack, Text, Title } from "@mantine/core";
import type { ReactNode } from "react";
import type { GetComponentSettingsResponse } from "../../gen/ui/v1/ui_pb";
import { invalidFlags } from "./flagInput";
import { countEdits, mergeSettings } from "./settings";
import { FilterEmpty, RebuildControls, SettingsFilterBar, SettingsLoad } from "./SettingsParts";
import { emptyReason, type Filtered, type SettingsFilter } from "./settingsFilter";
import { useComponentSettings, type ComponentSettings } from "./useComponentSettings";
import { useRebuild, type Rebuild } from "./useRebuild";
import type { FilterState } from "./useSettingsFilter";

/** 読めた設定値と、画面で変えている値と、ビルドし直す操作。 */
export interface LoadedSettings {
  res: GetComponentSettingsResponse;
  settings: ComponentSettings;
  rebuild: Rebuild;
}

/** component の設定値を読み、見出し title の下に出すページの枠。hint は、見出しの右に出す使い方。読めたら children を出す。 */
export function SettingsPage({
  component,
  title,
  hint,
  children,
}: {
  component: string;
  title: string;
  hint: string;
  children: (loaded: LoadedSettings) => ReactNode;
}) {
  const settings = useComponentSettings(component);
  const rebuild = useRebuild(component);
  return (
    <Stack component="section" aria-label={title} gap="sm">
      <Group gap="md" align="baseline">
        <Title order={2} size="h3">
          {title}
        </Title>
        <Text size="sm" c="dimmed">
          {hint}
        </Text>
      </Group>
      <SettingsLoad settings={settings}>{(res) => children({ res, settings, rebuild })}</SettingsLoad>
    </Stack>
  );
}

/**
 * 変えた値でビルドし直す操作と、絞り込める一覧。select は絞り込みで出す
 * ものを選び、children はそれを表にする。1件もなければ、表の代わりにその理由を出す。
 */
export function SettingsList<T>({
  loaded: { res, settings, rebuild },
  filtering: { filter, change },
  placeholder,
  select,
  children,
}: {
  loaded: LoadedSettings;
  filtering: FilterState;
  /** 絞り込みの入力の例。 */
  placeholder: string;
  select: (filter: SettingsFilter) => Filtered<T>;
  children: (shown: readonly T[]) => ReactNode;
}) {
  const filtered = select(filter);
  const empty = emptyReason(filtered, filter);
  return (
    <>
      <RebuildControls
        rebuild={rebuild}
        count={countEdits(res, settings.edits)}
        invalid={invalidFlags(res.flags, settings.edits.flags)}
        onRebuild={() => rebuild.rebuild(mergeSettings(res, settings.edits))}
      />
      <SettingsFilterBar filter={filter} filtered={filtered} placeholder={placeholder} onChange={change} />
      {empty ? (
        <FilterEmpty reason={empty} query={filter.query} onShowAll={() => change({ changedOnly: false })} />
      ) : (
        children(filtered.shown)
      )}
    </>
  );
}
