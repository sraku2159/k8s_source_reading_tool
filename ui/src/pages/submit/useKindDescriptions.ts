import { useEffect, useRef, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import type { Loadable } from "../../api/loadable";
import { describeFailure, kindKey } from "./submit";

/** 種類の説明を読んだ結果。byKind は kindKey ごとの説明で、読めなかった種類は入らない。unreadReason は読めなかった種類の元のエラー。 */
export type KindDescriptions =
  { state: "none" } | Loadable<{ byKind: ReadonlyMap<string, string>; unreadReason: string }>;

/**
 * 送信できる種類の説明を DescribeKinds でまとめて読む。種類の一覧を開いたときに load を呼んで読み始める（OpenAPI の文書を
 * すべて読むので、ページを開いただけでは読まない）。一度読めたら読み直さない。失敗したときは、次に一覧を開いたときに読み直す。
 */
export function useKindDescriptions() {
  const { objects } = useApi();
  const [descriptions, setDescriptions] = useState<KindDescriptions>({ state: "none" });
  const pending = useRef<AbortController>(null);
  useEffect(() => () => pending.current?.abort(), []);

  const load = () => {
    if (descriptions.state === "loading" || descriptions.state === "loaded") {
      return;
    }
    const controller = new AbortController();
    pending.current = controller;
    setDescriptions({ state: "loading" });
    objects.describeKinds({}, { signal: controller.signal }).then(
      (res) => {
        const byKind = new Map(res.descriptions.flatMap((d) => (d.kind ? [[kindKey(d.kind), d.description]] : [])));
        setDescriptions({ state: "loaded", byKind, unreadReason: res.unreadReason });
      },
      (err: unknown) => {
        if (!controller.signal.aborted) {
          setDescriptions({ state: "failed", failure: describeFailure("種類の説明の取得", err) });
        }
      },
    );
  };
  return { descriptions, load };
}
