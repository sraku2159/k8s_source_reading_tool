import type { FindNameReferencesResponse } from "../../gen/ui/v1/ui_pb";
import { groupReferences, type ReferencesLookup } from "./explain";
import { useNameLookup } from "./useNameLookup";

/** 使っている箇所を調べる要求の答え（FindNameReferences の応答）。 */
export type ReferencesAnswer = Pick<FindNameReferencesResponse, "component" | "searched" | "references">;

/**
 * find で名前を使っている箇所を調べる（説明パネルの関連）。key が変わると調べ直し、前の要求はやめる。component は、
 * まだビルドしていない（not_found）ときに出すコンポーネントの名前。
 */
export function useReferences(
  key: string,
  component: string,
  find: (signal: AbortSignal) => Promise<ReferencesAnswer>,
): ReferencesLookup {
  return useNameLookup(key, component, find, toReferences, "使っている箇所の取得");
}

function toReferences(res: ReferencesAnswer): ReferencesLookup {
  return {
    state: "found",
    component: res.component,
    searched: res.searched,
    groups: groupReferences(
      res.references.flatMap((r) => {
        const p = r.link?.position;
        return p ? [{ path: p.path, line: Number(p.line), function: r.function }] : [];
      }),
    ),
  };
}
