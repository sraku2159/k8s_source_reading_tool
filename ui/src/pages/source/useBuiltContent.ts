import { useCallback, useState } from "react";
import { Code } from "@connectrpc/connect";
import { useApi, useDropped, useEvents } from "../../api/ApiProvider";
import { failureNotice } from "../../api/failure";
import { type Loadable, useReloadable } from "../../api/loadable";
import type { OpenSourceResponse } from "../../gen/ui/v1/ui_pb";

/** dirty は、ビルドした作業ツリーに、コミットしていない変更があったか（OpenSourceResponse.dirty）。 */
interface BuiltContent {
  content: string;
  dirty: boolean;
}

const failure = (err: unknown) =>
  failureNotice("最後にビルドしたソースの読み込み", err, {
    [Code.NotFound]: "まだビルドしていないか、最後にビルドしたソースにこのファイルがありません",
  });

/**
 * component を最後にビルドしたソースでの、開いたファイル page の中身。ブレークポイントはこの中身の行番号で置く。開いたときに
 * 同じソースなら page の中身を使い、トレースを記録したときの違うソースで開いていれば読む。画面を開いているあいだに component の
 * 状態が変わるか、イベントが欠けたら、ビルドし直したかもしれないので読み直す（ビルドだけ成功して起動に失敗することもあるので、
 * 動き出したときに限らない）。
 */
export function useBuiltContent(component: string, page: OpenSourceResponse): Loadable<BuiltContent> {
  const { sources } = useApi();
  const { path, content, dirty } = page;
  const [changed, setChanged] = useState(false);
  const opened = !changed && page.traceSource?.match !== "different";
  const fetch = useCallback(
    (signal: AbortSignal): Promise<BuiltContent> =>
      opened
        ? Promise.resolve({ content, dirty })
        : sources
            .openSource({ component, file: path, line: 1n, traceId: "" }, { signal })
            .then((built) => ({ content: built.content, dirty: built.dirty })),
    [sources, component, path, content, dirty, opened],
  );
  const { value, reload } = useReloadable(fetch, failure);
  const readAgain = () => {
    setChanged(true);
    reload();
  };
  useEvents("component-state", (s) => {
    if (s.component === component) {
      readAgain();
    }
  });
  useDropped(readAgain);
  return opened ? { state: "loaded", content, dirty } : value;
}
