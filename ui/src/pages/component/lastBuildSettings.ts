import type { ClusterClient } from "../../api/client";
import { mergeSettings, noEdits, settingsNotice, type SettingsInput } from "./settings";
import { FailureError } from "../../api/failure";

/**
 * component の、最後に成功したビルドの設定値を読む。RebuildComponent は前の設定値を引き継がないので、設定値を変えずにビルドし直す
 * ときに渡す。失敗は、画面に出す知らせを持つ FailureError にする。
 */
export function lastBuildSettings(cluster: ClusterClient, component: string): Promise<SettingsInput> {
  return cluster.getComponentSettings({ component }).then(
    (res) => mergeSettings(res, noEdits),
    (err: unknown) => Promise.reject(new FailureError(settingsNotice(err, component))),
  );
}
