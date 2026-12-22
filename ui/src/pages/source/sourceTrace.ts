import { createContext, use } from "react";
import type { OpenSourceResponse, TraceSource } from "../../gen/ui/v1/ui_pb";
import { shortCommit } from "./source";

/**
 * 読んでいるトレースの ID。トレースのステップからソースを開く部品をこれで囲むと、最後のビルドではなく、トレースを記録した
 * ときのソースで開く（OpenSourceRequest.trace_id）。空なら最後のビルドのソースで開く。
 */
export const SourceTraceContext = createContext("");

/** 読んでいるトレースの ID。トレースから開いていなければ空。 */
export function useSourceTrace(): string {
  return use(SourceTraceContext);
}

/** 取り出したソースが消されているので、gopls に聞けないときの説明。 */
export const removedSourceNote =
  "このバージョンの取り出したソースが消されているので、使えません。このバージョンで起動し直すと、ソースを取り出し直して使えるようになります。";

/** トレースから開いたときに、ファイルが見つからなかったときに添える説明。 */
export const traceSourceMissingNote =
  "トレースを記録したときのソースを探しました。そのソースの git の履歴が消えているときは、同じバージョンで起動し直すと、取り直して開けるようになります。";

/** 開いたソースについての知らせ。warn は、読むときに気を付けることがあるとき。 */
export interface SourceNotice {
  text: string;
  warn: boolean;
}

/** 参照先の指定とコミット（例: v1.36.0、コミット 0123456789ab）。指定がなければコミットだけ。 */
function versionText(ref: string, commit: string): string {
  const at = `コミット ${shortCommit(commit)}`;
  return ref === "" ? at : `${ref}、${at}`;
}

/** 最後のビルドと、書き換えだけが違うか。 */
function onlyEditsDiffer(commit: string, source: TraceSource): boolean {
  return source.match === "different" && source.currentCommit === commit;
}

/** 最後のビルドの説明。まだビルドしていないときは、そう書く。 */
function currentText(component: string, commit: string, source: TraceSource): string {
  const { currentRef, currentCommit } = source;
  if (currentCommit === "") {
    return `${component} は、このツールを起動してからまだビルドしていません。`;
  }
  return onlyEditsDiffer(commit, source)
    ? `最後にビルドした ${component} は、コミットは同じで、書き換えた中身が違います。ここで書き換えると、このトレースのソースをもとにするので、あとの書き換えは入りません。`
    : `最後にビルドした ${component} は、違うソース（${versionText(currentRef, currentCommit)}）です。`;
}

/**
 * トレースから開いたソースについて、知らせること。最後のビルドと同じソースで、gopls にも聞けるなら、何も知らせない。
 */
export function sourceNotices(
  component: string,
  page: Pick<OpenSourceResponse, "commit" | "traceSource">,
): SourceNotice[] {
  const source = page.traceSource;
  if (!source) {
    return [];
  }
  const opened = versionText(source.ref, page.commit);
  const which: Record<string, SourceNotice> = {
    different: {
      text: `このトレースを記録したときのソース（${opened}）で開いています。${currentText(component, page.commit, source)}`,
      warn: false,
    },
    unknown: {
      text: `このトレースには、${component} をどのソースで記録したかが残っていません。最後にビルドしたソース（${opened}）で開いているので、色を付けた行が、記録した処理とずれていることがあります。`,
      warn: true,
    },
  };
  const notice = which[source.match];
  return [
    ...(notice ? [notice] : []),
    ...(source.removed
      ? [
          {
            text: `取り出したソースが消されているので、定義、実装、呼び出し元の検索と、変数や関数の色分けは使えません。ファイルの中身は git の履歴から出しています。${source.ref === "" ? "このバージョン" : source.ref} で起動し直すと、ソースを取り出し直して使えるようになります。`,
            warn: true,
          },
        ]
      : []),
  ];
}

/** 開いたソースを書き換えられない理由。書き換えられるなら undefined。 */
export function whyNotEditable(
  component: string,
  { commit, traceSource: source }: Pick<OpenSourceResponse, "commit" | "traceSource">,
): string | undefined {
  return source?.match === "different" && !onlyEditsDiffer(commit, source)
    ? `最後のビルドと違うソースなので、ここでは書き換えられません。書き換えるには、${component} をこのバージョンで起動し直すか、いまのビルドで記録したトレースから開いてください。`
    : undefined;
}
