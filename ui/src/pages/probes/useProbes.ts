import type { MessageInitShape } from "@bufbuild/protobuf";
import { useCallback, useEffect } from "react";
import { useApi } from "../../api/ApiProvider";
import { useAction, useReloadable, type Loadable } from "../../api/loadable";
import type { ListedProbe, ProbeChange, ProbeDefinitionSchema } from "../../gen/ui/v1/ui_pb";
import { useCurrentGoal } from "../goal/CurrentGoal";
import { changeNote, type ChangeNote } from "./changeNote";
import { describeProbeError } from "./probes";

/** 観測する箇所の一覧の状態。 */
export type ProbeList = Loadable<{ probes: ListedProbe[] }>;

/** 操作の結果。ok なら note に、記録の途中に反映できなかったものの説明が入ることがある。 */
export type ProbeActionResult = { ok: true; note?: ChangeNote } | { ok: false };

const listFailure = (err: unknown) => describeProbeError("観測する箇所の一覧の取得", err);

/**
 * component の観測する箇所の一覧。開いたときに ListProbes で読み、操作（足す、外す、戻す）のあとに読み直す。
 * 操作に失敗したときの文は actionError に出す。コンポーネントが変わるときは、呼び出し側が key で作り直す。
 */
export function useProbes(component: string) {
  const { probes } = useApi();
  const fetch = useCallback(
    (signal: AbortSignal) => probes.listProbes({ component }, { signal }).then((res) => ({ probes: res.probes })),
    [probes, component],
  );
  const { value: list, reload } = useReloadable(fetch, listFailure);
  // 読んでいるゴールを替えると、観測する箇所もそのゴールのものに替わる。changes は、イベントが欠けたとき（バックエンドが起動し
  // 直したときも含む）にも増える。
  const { changes } = useCurrentGoal();
  useEffect(() => {
    if (changes > 0) {
      reload();
    }
  }, [changes, reload]);
  const { error: actionError, act } = useAction(describeProbeError, reload);
  /** 操作を行い、変更を記録の途中に反映できなかったときは、その説明を note にして返す。 */
  const change = (action: string, call: () => Promise<{ change?: ProbeChange }>): Promise<ProbeActionResult> =>
    act(action, call).then((r) => (r.ok ? { ok: true, note: changeNote(r.value.change) } : r));

  return {
    list,
    actionError,
    set: (definition: MessageInitShape<typeof ProbeDefinitionSchema>) =>
      change("観測する箇所の追加", () => probes.setProbe({ definition })),
    remove: (id: string) => change("観測する箇所を外す操作", () => probes.removeProbe({ component, id })),
    restore: (id: string) => change("観測する箇所を戻す操作", () => probes.restoreProbe({ component, id })),
  };
}
