import { useParams } from "react-router";
import type { FeatureGateSetting, GetComponentSettingsResponse } from "../../gen/ui/v1/ui_pb";
import { LoadedCell, NotRunningNote, RebuildControls, SettingsLoad } from "./SettingsParts";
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
    <section aria-label="feature gate">
      <h2>feature gate</h2>
      <SettingsLoad settings={settings}>
        {(res) => <GatesView res={res} settings={settings} rebuild={rebuild} />}
      </SettingsLoad>
    </section>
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
    return <p>このコンポーネントには feature gate がありません。</p>;
  }
  return (
    <>
      <NotRunningNote running={res.running} />
      <RebuildControls
        rebuild={rebuild}
        count={countEdits(res, settings.edits)}
        onRebuild={() => rebuild.rebuild(mergeSettings(res, settings.edits))}
      />
      <table>
        <thead>
          <tr>
            <th scope="col">名前</th>
            <th scope="col">有効</th>
            <th scope="col">デフォルト値</th>
            <th scope="col">ステージ</th>
            <th scope="col">起動時に読んだ値</th>
            <th scope="col">KEP</th>
          </tr>
        </thead>
        <tbody>
          {res.featureGates.map((g) => (
            <GateRow key={g.name} gate={g} running={res.running} settings={settings} />
          ))}
        </tbody>
      </table>
    </>
  );
}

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
    <tr>
      <th scope="row">{gate.name}</th>
      <td>
        <input
          type="checkbox"
          aria-label={`${gate.name} を有効にする`}
          checked={enabled}
          disabled={gate.lockToDefault}
          onChange={(e) => settings.editGate(gate.name, e.target.checked)}
        />
        {gate.lockToDefault ? "（デフォルト値に固定）" : null}
      </td>
      <td>{enabledLabel(gate.default)}</td>
      <td>{gate.stage}</td>
      <LoadedCell
        running={running}
        loaded={gate.loaded === undefined ? undefined : enabledLabel(gate.loaded)}
        pending={gatePending(gate)}
      />
      <td>{gate.kep ? <KepLink kep={gate.kep} /> : null}</td>
    </tr>
  );
}

function KepLink({ kep }: { kep: NonNullable<FeatureGateSetting["kep"]> }) {
  const label = kepLabel(kep);
  return kep.url ? (
    <a href={kep.url} target="_blank" rel="noreferrer">
      {label}
    </a>
  ) : (
    <>{label}</>
  );
}
