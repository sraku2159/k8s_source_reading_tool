import { useRef, useState } from "react";
import { useApi, useEvents } from "../../api/ApiProvider";
import { errorText } from "../../api/failure";
import { findState } from "../../cluster/componentState";
import { useRunningOperation } from "../../cluster/useRunningOperation";
import { useComponentStates } from "../../cluster/useComponentStates";
import { useUnrecorded, type Unrecorded } from "../../cluster/useUnrecorded";
import {
  currentEdit,
  currentEditErrorMessage,
  failedRebuildStep,
  rebuildCause,
  rebuildEnd,
  rebuildErrorMessage,
  rebuildFailureText,
  type RebuildCause,
  type RebuildStep,
  type SettingsInput,
} from "./settings";

/** ビルドし直しを始めたときの知らせ。 */
const startedNotice = "ビルドし直しを始めました。進み具合は上の状態に出ます。";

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
  /** 最後の失敗が、始めたあとのビルドか起動の失敗なら、その手順。 */
  failedStep?: RebuildStep;
}

/** ビルドし直したコンポーネントの起動を、最初から記録するかの選択と、記録できなかった知らせ。 */
export interface RecordChoice {
  /** 次のビルドし直しで、起動を最初から記録するか。 */
  record: boolean;
  setRecord: (record: boolean) => void;
  /** 最後のビルドし直しで、起動を記録できなかったことの知らせ。 */
  unrecorded: readonly Unrecorded[];
}

/** 終わったビルドし直しの結果に、失敗の原因の出し方を足したもの。 */
export interface RebuildResult extends RebuildStatus {
  /** 失敗の原因を読める所。失敗していないか、元の誤りのほかに手がかりがなければ undefined。 */
  cause?: RebuildCause;
}

/** ビルドし直しの進み具合と、ビルドし直す操作。 */
export interface Rebuild extends RebuildResult, RecordChoice {
  /** 今重ねている書き換えの版の ID（component-state のイベントで更新する）。重ねていなければ空。 */
  edit: string;
  /** 進行中のクラスタの操作の名前（なければ空）。進行中はビルドし直せない（頼んでもバックエンドが断る）。 */
  operation: string;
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
  const { operation, reload: reloadOperation } = useRunningOperation();
  // 終わりの知らせを受け取れなかった（バックエンドの再起動など）とき、押せないままにならないように、進行中の操作がなくなったら待つのを
  // やめる。
  const [lastOperation, setLastOperation] = useState(operation);
  if (operation !== lastOperation) {
    setLastOperation(operation);
    if (operation === "" && status.waiting) {
      setStatus({ ...status, waiting: false });
    }
  }
  // いまのビルドし直しで失敗した手順。終わりの知らせ（rebuild）は、どの手順で失敗したかを持たないので、先に届くものを覚える。
  const failedStep = useRef<RebuildStep>(undefined);
  const [record, setRecord] = useState(false);
  const { unrecorded, clear: clearUnrecorded } = useUnrecorded();

  const rebuild = (settings: SettingsInput, edit?: string) => {
    setStatus({ sending: true, waiting: false });
    clearUnrecorded();
    failedStep.current = undefined;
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
          () => setStatus((prev) => (prev.sending ? { sending: false, waiting: true, notice: startedNotice } : prev)),
          (err: unknown) => Promise.reject(new Error(rebuildErrorMessage(err, { withEdit: e !== "", record }))),
        ),
      )
      .catch((err: unknown) => setStatus({ sending: false, waiting: false, error: errorText(err) }))
      .finally(reloadOperation);
  };
  useEvents("cluster-progress", (p) => {
    const step = failedRebuildStep(p, component);
    if (step) {
      failedStep.current = step;
    }
    const end = rebuildEnd(p, component);
    if (!end) {
      return;
    }
    const failed = failedStep.current;
    setStatus((prev) => {
      if (!prev.sending && !prev.waiting && prev.notice !== startedNotice) {
        return prev;
      }
      return end.ok
        ? { sending: false, waiting: false, notice: "ビルドし直して、起動しました。" }
        : {
            sending: false,
            waiting: false,
            error: rebuildFailureText(failed),
            errorDetail: end.error,
            failedStep: failed,
          };
    });
  });
  return {
    ...status,
    cause: rebuildCause(status.failedStep, findState(states, component)),
    edit: currentEdit(states, component),
    operation,
    record,
    setRecord,
    // 起動するのはこのコンポーネントだけなので、対象のない知らせも、このコンポーネントのものとして出す。
    unrecorded: unrecorded.map((u) => ({ target: u.target || component, error: u.error })),
    rebuild,
  };
}
