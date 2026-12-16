import { useState } from "react";
import { useApi, useEvents } from "../../api/ApiProvider";
import { rebuildEnd, rebuildErrorMessage, type SettingsInput } from "./settings";

/** ビルドし直しの進み具合。 */
export interface RebuildStatus {
  /** RebuildComponent を呼んでいる最中か。 */
  sending: boolean;
  /** 始めたビルドし直しが、まだ終わっていないか。 */
  waiting: boolean;
  /** 最後の結果の知らせ（画面に出す文）。 */
  notice?: string;
  /** 最後の失敗（画面に出す文）。 */
  error?: string;
}

/** ビルドし直しの進み具合と、ビルドし直す操作。 */
export interface Rebuild extends RebuildStatus {
  /** settings でビルドし直す。edit は重ねる書き換えの版の ID で、空なら重ねない。 */
  rebuild: (settings: SettingsInput, edit?: string) => void;
}

/**
 * component を settings でビルドし直す。RebuildComponent はすぐに返るので、終わったことは cluster-progress の
 * イベントで知る（rebuildEnd）。失敗したら、その理由を出す。
 */
export function useRebuild(component: string): Rebuild {
  const { cluster } = useApi();
  const [status, setStatus] = useState<RebuildStatus>({ sending: false, waiting: false });

  const rebuild = (settings: SettingsInput, edit = "") => {
    setStatus({ sending: true, waiting: false });
    cluster.rebuildComponent({ component, settings, edit }).then(
      // 応答より先に終わりのイベントが届いていたら（sending が終わっていたら）、その結果を残す。
      () =>
        setStatus((prev) =>
          prev.sending
            ? { sending: false, waiting: true, notice: "ビルドし直しを始めました。進み具合は上の状態に出ます。" }
            : prev,
        ),
      (err: unknown) => setStatus({ sending: false, waiting: false, error: rebuildErrorMessage(err, edit !== "") }),
    );
  };
  useEvents("cluster-progress", (p) => {
    const end = rebuildEnd(p, component);
    if (!end) {
      return;
    }
    setStatus((prev) => {
      if (!prev.sending && !prev.waiting) {
        return prev;
      }
      return end.ok
        ? { sending: false, waiting: false, notice: "ビルドし直して、起動しました。" }
        : { sending: false, waiting: false, error: `ビルドし直しに失敗しました: ${end.error}` };
    });
  });
  return { ...status, rebuild };
}
