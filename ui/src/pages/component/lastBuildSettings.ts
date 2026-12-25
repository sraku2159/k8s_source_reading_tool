import type { ClusterClient } from "../../api/client";
import { mergeSettings, noEdits, settingsErrorMessage, type SettingsInput } from "./settings";

/**
 * component の、最後に成功したビルドの設定値を読む。RebuildComponent は前の設定値を引き継がないので、設定値を変えずにビルドし直す
 * ときに渡す。失敗は、画面に出す文を持つ Error にする。
 */
export function lastBuildSettings(cluster: ClusterClient, component: string): Promise<SettingsInput> {
  return cluster.getComponentSettings({ component }).then(
    (res) => mergeSettings(res, noEdits),
    (err: unknown) => Promise.reject(new Error(settingsErrorMessage(err, component))),
  );
}
