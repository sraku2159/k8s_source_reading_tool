import { useParams } from "react-router";
import type { FlagSetting, GetComponentSettingsResponse } from "../gen/ui/v1/ui_pb";
import { LoadedCell, NotRunningNote, RebuildControls, SettingsLoad } from "./component/SettingsParts";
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
    <section aria-label="設定値">
      <h2>設定値</h2>
      <SettingsLoad settings={settings}>
        {(res) => <FlagsView res={res} settings={settings} rebuild={rebuild} />}
      </SettingsLoad>
    </section>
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
      <p>値を空にすると、デフォルト値に戻ります。</p>
      <RebuildControls
        rebuild={rebuild}
        count={countEdits(res, settings.edits)}
        onRebuild={() => rebuild.rebuild(mergeSettings(res, settings.edits))}
      />
      <table>
        <thead>
          <tr>
            <th scope="col">名前</th>
            <th scope="col">値</th>
            <th scope="col">デフォルト値</th>
            <th scope="col">起動時に読んだ値</th>
            <th scope="col">説明</th>
          </tr>
        </thead>
        {groupBySection(res.flags).map((group, i) => (
          <tbody key={`${i}-${group.section}`}>
            {group.section ? (
              <tr>
                <th scope="colgroup" colSpan={5}>
                  {group.section}
                </th>
              </tr>
            ) : null}
            {group.flags.map((f) => (
              <FlagRow key={f.name} flag={f} running={res.running} settings={settings} />
            ))}
          </tbody>
        ))}
      </table>
    </>
  );
}

function FlagRow({ flag, running, settings }: { flag: FlagSetting; running: boolean; settings: ComponentSettings }) {
  const text = Object.hasOwn(settings.edits.flags, flag.name) ? settings.edits.flags[flag.name] : flagText(flag);
  return (
    <tr>
      <th scope="row">
        <code>--{flag.name}</code> {flag.type}
      </th>
      <td>
        <input
          type="text"
          aria-label={`--${flag.name} の値`}
          value={text}
          placeholder={flag.default}
          onChange={(e) => settings.editFlag(flag.name, e.target.value)}
        />
      </td>
      <td>{flag.default}</td>
      <LoadedCell running={running} loaded={flag.loaded} pending={flagPending(flag)} />
      <td>{flag.description}</td>
    </tr>
  );
}
