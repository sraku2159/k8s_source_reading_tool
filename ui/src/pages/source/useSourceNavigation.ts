import { useEffect, useRef, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import type { SourceLink } from "../../gen/ui/v1/ui_pb";
import { describeSourceError } from "./source";
import { useSourceTrace } from "./sourceTrace";
import { plainNotice, type FailureNotice } from "../../api/failure";

/** 選んだ識別子。line は行番号、column は識別子の頭の、行の頭からのバイトの位置（どちらも 1 から）。 */
export interface SourceSelection {
  line: number;
  column: number;
  name: string;
}

/** 識別子から探すもの。definition は定義、implementations は実装、callers は呼び出し元。 */
export type NavigationKind = "definition" | "implementations" | "callers";

const navigationWords: Record<NavigationKind, { action: string; noun: string }> = {
  definition: { action: "定義の検索", noun: "定義" },
  implementations: { action: "実装の検索", noun: "実装" },
  callers: { action: "呼び出し元の検索", noun: "呼び出し元" },
};

/** 探した結果の状態。 */
export type Navigation =
  | { state: "idle" }
  | { state: "loading" }
  | { state: "failed"; failure: FailureNotice }
  | { state: "loaded"; title: string; links: SourceLink[] };

/**
 * component の path の中で選んだ識別子から、定義、実装、呼び出し元を探す。定義が1つだけなら、一覧を出さずに
 * onOpen でそのまま開く。reset で結果を消す。探しているあいだに、別のものを探すか、reset するか、部品がなくなったら、前の要求は
 * やめて、その答えは使わない。blocked は、開いたソースで検索を使えない理由（whyNoNavigation）で、あれば探さずに理由を出す。
 */
export function useSourceNavigation(
  component: string,
  path: string,
  onOpen: (link: SourceLink) => void,
  blocked?: string,
) {
  const { sources } = useApi();
  const traceId = useSourceTrace();
  const [nav, setNav] = useState<Navigation>({ state: "idle" });
  const pending = useRef<AbortController>(null);
  useEffect(() => () => pending.current?.abort(), []);

  const find = (kind: NavigationKind, sel: SourceSelection) => {
    pending.current?.abort();
    if (blocked !== undefined) {
      setNav({ state: "failed", failure: plainNotice(blocked) });
      return;
    }
    const position = { path, line: BigInt(sel.line), column: BigInt(sel.column) };
    const { action, noun } = navigationWords[kind];
    const controller = new AbortController();
    const { signal } = controller;
    pending.current = controller;
    setNav({ state: "loading" });
    const request = {
      definition: () => sources.findDefinition({ component, position, traceId }, { signal }),
      implementations: () => sources.findImplementations({ component, position, traceId }, { signal }),
      callers: () => sources.findCallers({ component, position, traceId }, { signal }),
    }[kind]();
    request.then(
      ({ links }) => {
        if (signal.aborted) {
          return;
        }
        // 定義が1つだけなら、そのまま開く。
        if (kind === "definition" && links.length === 1 && links[0]) {
          setNav({ state: "idle" });
          onOpen(links[0]);
          return;
        }
        setNav({ state: "loaded", title: `${sel.name} の${noun}`, links });
      },
      (err: unknown) => {
        if (!signal.aborted) {
          setNav({ state: "failed", failure: describeSourceError(action, err) });
        }
      },
    );
  };

  const reset = () => {
    pending.current?.abort();
    setNav({ state: "idle" });
  };
  return { nav, find, reset };
}
