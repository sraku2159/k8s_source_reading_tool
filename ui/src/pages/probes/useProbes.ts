import type { MessageInitShape } from "@bufbuild/protobuf";
import { useCallback, useEffect, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import type { ListedProbe, ProbeChange, ProbeDefinitionSchema } from "../../gen/ui/v1/ui_pb";
import { describeProbeError, notAppliedNote } from "./probes";

/** 観測する箇所の一覧の状態。 */
export type ProbeList =
  { state: "loading" } | { state: "failed"; message: string } | { state: "loaded"; probes: ListedProbe[] };

/** 操作の結果。ok なら note に「反映できなかった」の文が入ることがある。 */
export type ProbeActionResult = { ok: true; note?: string } | { ok: false };

/**
 * component の観測する箇所の一覧。開いたときに ListProbes で読み、操作（足す、外す、戻す）のあとに読み直す。
 * 操作に失敗したときの文は actionError に出す。コンポーネントが変わるときは、呼び出し側が key で作り直す。
 */
export function useProbes(component: string) {
  const { probes } = useApi();
  const [list, setList] = useState<ProbeList>({ state: "loading" });
  const [actionError, setActionError] = useState<string>();
  const [tick, setTick] = useState(0);
  const reload = useCallback(() => setTick((t) => t + 1), []);

  useEffect(() => {
    const controller = new AbortController();
    probes.listProbes({ component }, { signal: controller.signal }).then(
      (res) => {
        if (!controller.signal.aborted) {
          setList({ state: "loaded", probes: res.probes });
        }
      },
      (err: unknown) => {
        if (!controller.signal.aborted) {
          setList({ state: "failed", message: describeProbeError("観測する箇所の一覧の取得", err) });
        }
      },
    );
    return () => controller.abort();
  }, [probes, component, tick]);

  /** 操作 run を行い、成否にかかわらず読み直す。失敗したら action の文を actionError に出す。 */
  const act = (action: string, run: () => Promise<{ change?: ProbeChange }>): Promise<ProbeActionResult> => {
    setActionError(undefined);
    return run().then(
      (res) => {
        reload();
        return { ok: true, note: notAppliedNote(res.change?.notApplied ?? "") };
      },
      (err: unknown) => {
        setActionError(describeProbeError(action, err));
        reload();
        return { ok: false };
      },
    );
  };

  return {
    list,
    actionError,
    set: (definition: MessageInitShape<typeof ProbeDefinitionSchema>) =>
      act("観測する箇所の追加", () => probes.setProbe({ definition })),
    remove: (id: string) => act("観測する箇所を外す操作", () => probes.removeProbe({ component, id })),
    restore: (id: string) => act("観測する箇所を戻す操作", () => probes.restoreProbe({ component, id })),
  };
}
