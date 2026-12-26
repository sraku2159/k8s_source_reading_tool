import { useCallback, useEffect, useRef, useState } from "react";
import { useApi, useDropped, useEvents } from "../../api/ApiProvider";
import type { GetComponentSettingsResponse } from "../../gen/ui/v1/ui_pb";
import { noEdits, pruneEdits, rebuildEnd, settingsNotice, type Edits } from "./settings";
import type { FailureNotice } from "../../api/failure";

/** 設定値の読み込みの結果と、画面で変えた値。 */
export interface SettingsState {
  /** 最後に読めた設定値。まだ読めていなければ持たない。 */
  res?: GetComponentSettingsResponse;
  /** 最後の読み込みの失敗の知らせ。読めたら消える。 */
  error?: FailureNotice;
  edits: Edits;
}

/** 設定値の画面の状態と、変更の操作。 */
export interface ComponentSettings extends SettingsState {
  editFlag: (name: string, text: string) => void;
  editGate: (name: string, enabled: boolean) => void;
}

/**
 * component の設定値と feature gate を読み、画面で変えた値を持つ。開いたとき、そのコンポーネントの状態が
 * 変わったとき（ビルドし直して起動し直したときなど）、ビルドし直しの手順が終わったとき、イベントが欠けたときに
 * 取り直す。取り直したら、もう反映された変更を捨てる。
 */
export function useComponentSettings(component: string): ComponentSettings {
  const { cluster } = useApi();
  // component を持っておき、別のコンポーネントに移ったら前の結果と変更を使わない。
  const [state, setState] = useState<SettingsState & { component: string }>({ component, edits: noEdits });
  // 取り直しが重なったとき、最後に始めたものの結果だけを使う。
  const latest = useRef(0);

  const reload = useCallback(
    (signal?: AbortSignal) => {
      latest.current += 1;
      const id = latest.current;
      return cluster.getComponentSettings({ component }, { signal }).then(
        (res) => {
          if (id === latest.current) {
            setState((prev) => ({ component, res, edits: pruneEdits(res, current(prev, component).edits) }));
          }
        },
        (err: unknown) => {
          if (id === latest.current && !signal?.aborted) {
            setState((prev) => ({ ...current(prev, component), error: settingsNotice(err, component) }));
          }
        },
      );
    },
    [cluster, component],
  );

  useEffect(() => {
    const controller = new AbortController();
    void reload(controller.signal);
    return () => controller.abort();
  }, [reload]);
  useEvents("component-state", (s) => {
    if (s.component === component) {
      void reload();
    }
  });
  useEvents("cluster-progress", (p) => {
    if (rebuildEnd(p, component)) {
      void reload();
    }
  });
  useDropped(() => void reload());

  const editFlag = useCallback(
    (name: string, text: string) =>
      setState((prev) => {
        const cur = current(prev, component);
        return { ...cur, edits: { ...cur.edits, flags: { ...cur.edits.flags, [name]: text } } };
      }),
    [component],
  );
  const editGate = useCallback(
    (name: string, enabled: boolean) =>
      setState((prev) => {
        const cur = current(prev, component);
        return { ...cur, edits: { ...cur.edits, featureGates: { ...cur.edits.featureGates, [name]: enabled } } };
      }),
    [component],
  );
  const { res, error, edits } = current(state, component);
  return { res, error, edits, editFlag, editGate };
}

/** state が component のものならそのまま、別のコンポーネントのものなら空の状態を返す。 */
function current(
  state: SettingsState & { component: string },
  component: string,
): SettingsState & { component: string } {
  return state.component === component ? state : { component, edits: noEdits };
}
