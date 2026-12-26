import type { SourceLink } from "../../gen/ui/v1/ui_pb";
import { definitionFound, type DefinitionLookup } from "./explain";
import { useNameLookup } from "./useNameLookup";

/** 定義を調べる要求の答え（FindKindDefinition と FindFlagDefinition の応答）。 */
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
  return useNameLookup(key, component, find, toDefinition, "定義の場所の取得");
}

function toDefinition(res: DefinitionAnswer): DefinitionLookup {
  return definitionFound(
    res.component,
    res.links.map((l) => l.position),
  );
}
