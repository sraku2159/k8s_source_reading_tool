import { useState } from "react";
import { useApi, useEvents } from "../../api/ApiProvider";
import { errorText } from "../../api/failure";
import { useComponentStates } from "../../cluster/useComponentStates";
import { useUnrecorded, type Unrecorded } from "../../cluster/useUnrecorded";
import { currentEdit, currentEditErrorMessage, rebuildEnd, rebuildErrorMessage, type SettingsInput } from "./settings";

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
  /** 最後の失敗の、バックエンドの元の誤り（英語）。 */
  errorDetail?: string;
}

/** ビルドし直したコンポーネントの起動を、最初から記録するかの選択と、記録できなかった知らせ。 */
export interface RecordChoice {
  /** 次のビルドし直しで、起動を最初から記録するか。 */
  record: boolean;
  setRecord: (record: boolean) => void;
  /** 最後のビルドし直しで、起動を記録できなかったことの知らせ。 */
  unrecorded: readonly Unrecorded[];
}

/** ビルドし直しの進み具合と、ビルドし直す操作。 */
export interface Rebuild extends RebuildStatus, RecordChoice {
  /** 今重ねている書き換えの版の ID（component-state のイベントで更新する）。重ねていなければ空。 */
  edit: string;
  /**
   * settings でビルドし直す。edit は重ねる書き換えの版の ID で、空なら重ねない。渡さなければ、今重ねている版を
   * 押したときに GetStatus で読み、その版を重ねたままにする（RebuildComponent は前の版を引き継がないため）。
   */
  rebuild: (settings: SettingsInput, edit?: string) => void;
}

/**
 * component を settings でビルドし直す。RebuildComponent はすぐに返るので、終わったことは cluster-progress の
 * イベントで知る（rebuildEnd）。失敗したら、その理由を出す。record を選んでいれば、起動を最初から記録する。
 */
export function useRebuild(component: string): Rebuild {
  const { cluster } = useApi();
  const [status, setStatus] = useState<RebuildStatus>({ sending: false, waiting: false });
  const { states } = useComponentStates();
  const [record, setRecord] = useState(false);
  const { unrecorded, clear: clearUnrecorded } = useUnrecorded();

  const rebuild = (settings: SettingsInput, edit?: string) => {
    setStatus({ sending: true, waiting: false });
    clearUnrecorded();
    const layered =
      edit !== undefined
        ? Promise.resolve(edit)
        : cluster.getStatus({}).then(
            (res) => currentEdit(res.components, component),
            (err: unknown) => Promise.reject(new Error(currentEditErrorMessage(err))),
          );
    // 失敗は、どちらも画面に出す文を持つ Error にして、最後にまとめて出す。
    layered
      .then((e) =>
        cluster.rebuildComponent({ component, settings, edit: e, record }).then(
          // 応答より先に終わりのイベントが届いていたら（sending が終わっていたら）、その結果を残す。
          () =>
            setStatus((prev) =>
              prev.sending
                ? { sending: false, waiting: true, notice: "ビルドし直しを始めました。進み具合は上の状態に出ます。" }
                : prev,
            ),
          (err: unknown) => Promise.reject(new Error(rebuildErrorMessage(err, { withEdit: e !== "", record }))),
        ),
      )
      .catch((err: unknown) => setStatus({ sending: false, waiting: false, error: errorText(err) }));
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
        : { sending: false, waiting: false, error: "ビルドし直しに失敗しました。", errorDetail: end.error };
    });
  });
  return {
    ...status,
    edit: currentEdit(states, component),
    record,
    setRecord,
    // 起動するのはこのコンポーネントだけなので、対象のない知らせも、このコンポーネントのものとして出す。
    unrecorded: unrecorded.map((u) => ({ target: u.target || component, error: u.error })),
    rebuild,
  };
}
