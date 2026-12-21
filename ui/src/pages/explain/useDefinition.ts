import { Code, ConnectError } from "@connectrpc/connect";
import { useEffect, useEffectEvent, useState } from "react";
import type { SourceLink } from "../../gen/ui/v1/ui_pb";
import { describeFailure } from "../submit/submit";
import { definitionFound, type DefinitionLookup } from "./explain";

/** 定義を調べる要求の答え（FindKindDefinition と FindFlagDefinition の答え）。 */
export interface DefinitionAnswer {
  component: string;
  links: readonly SourceLink[];
}

/**
 * find で定義の場所を調べる。key が変わると調べ直し、前の要求はやめる。key が undefined なら調べず、unavailable を
 * 返す。component は、まだビルドしていない（not_found）ときに出すコンポーネントの名前。
 */
export function useDefinition(
  key: string | undefined,
  component: string,
  find: (signal: AbortSignal) => Promise<DefinitionAnswer>,
): DefinitionLookup {
  const [state, setState] = useState<{ key: string; lookup: DefinitionLookup }>();
  const run = useEffectEvent((signal: AbortSignal) => find(signal));
  useEffect(() => {
    if (key === undefined) {
      return;
    }
    const controller = new AbortController();
    run(controller.signal).then(
      (res) =>
        setState({
          key,
          lookup: definitionFound(
            res.component,
            res.links.map((l) => l.position),
          ),
        }),
      (err: unknown) => {
        if (controller.signal.aborted) {
          return;
        }
        const lookup: DefinitionLookup =
          err instanceof ConnectError && err.code === Code.NotFound
            ? { state: "notBuilt", component }
            : { state: "failed", message: describeFailure("定義の場所の取得", err) };
        setState({ key, lookup });
      },
    );
    return () => controller.abort();
  }, [key, component]);
  if (key === undefined) {
    return { state: "unavailable" };
  }
  return state?.key === key ? state.lookup : { state: "loading" };
}
