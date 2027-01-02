import { createContext, use } from "react";
import type { OpenSourceResponse, TraceSource } from "../../gen/ui/v1/ui_pb";
import { libraryName, shortCommit } from "./source";

/**
 * 読んでいるトレースの ID。トレースのステップからソースを開く部品をこれで囲むと、最後のビルドではなく、トレースを記録した
 * ときのソースで開く（OpenSourceRequest.trace_id）。空なら最後のビルドのソースで開く。
 */
export const SourceTraceContext = createContext("");

/** 読んでいるトレースの ID。トレースから開いていなければ空。 */
export function useSourceTrace(): string {
  return use(SourceTraceContext);
}

/** トレースから開いたときに、ファイルが見つからなかったときに添える説明。 */
export const traceSourceMissingNote =
  "トレースから開いたので、記録したときのソースの中を探しました（記録が残っていなければ、最後のビルドのソースの中）。そのソースが手元から消えているときは、同じコミットで起動し直すと、取り直して開けるようになることがあります。";

/** 開いたソースについての通知。warn は、読むときに気を付けることがあるとき。 */
export interface SourceNotice {
  text: string;
  warn: boolean;
}

/** トレースから開いたソースのうち、通知を決めるのに使うもの。 */
type OpenedSource = Pick<OpenSourceResponse, "commit" | "traceSource" | "library">;

/** 参照先の指定とコミット（例: v1.36.0、コミット 0123456789ab）。指定がなければコミットだけ。 */
function versionText(ref: string, commit: string): string {
  const at = `コミット ${shortCommit(commit)}`;
  return ref === "" ? at : `${ref}、${at}`;
}

/**
 * 開いたソースで、定義、実装、呼び出し元の検索と色分けが使えない理由（TraceSource.navigation）。使えるなら undefined。
 * 戻し方はコミットで書く。参照先の指定がブランチだと、同じ指定で起動し直しても、新しいコミットになることがあるため。
 */
export function whyNoNavigation({ commit, traceSource }: OpenedSource): string | undefined {
  switch (traceSource?.navigation) {
    case undefined:
    case "":
      return undefined;
    case "removed":
      return `取り出したソースが消されているので、使えません。コミット ${shortCommit(commit)} で起動し直すと、ソースを取り出し直して使えるようになります。`;
    case "work-tree":
      return "作業ツリーの中身が、このトレースを記録したときから変わっているかもしれないので、使えません。いまの作業ツリーをビルドして、トレースを取り直すと使えます。";
    default:
      return "このソースでは使えません。";
  }
}

/**
 * 開いたソースと、最後のビルドのソースの違い。none は、まだ何もビルドしていないこと。ほかは、コミットが同じときの違いで、work-tree は
 * 作業ツリーで記録したこと、built-work-tree は、取り出したソースで記録したあと、作業ツリーをビルドしたこと、edits は重ねた書き換えだけ、
 * repository は取り出したリポジトリだけが違うこと。
 */
type Difference = "none" | "commit" | "work-tree" | "built-work-tree" | "edits" | "repository";

/**
 * バックエンド（usecase の sameBuild）はコミット、作業ツリー、取り出したリポジトリ、書き換えを比べるが、応答には違うことしか
 * 入れない。作業ツリーのビルドは参照先の指定（currentRef）を持たず、取り出したソースのビルドは必ず持つので、それで見分ける。
 */
function differenceOf(commit: string, source: TraceSource): Difference {
  if (source.currentCommit === "") {
    return "none";
  }
  if (source.currentCommit !== commit) {
    return "commit";
  }
  if (source.navigation === "work-tree") {
    return "work-tree";
  }
  if (source.currentRef === "") {
    return "built-work-tree";
  }
  return source.edit === source.currentEdit ? "repository" : "edits";
}

/** 最後のビルドの説明。 */
function currentText(component: string, commit: string, source: TraceSource): string {
  const last = `最後にビルドした ${component} は、`;
  switch (differenceOf(commit, source)) {
    case "none":
      return `${component} は、このツールを起動してからまだビルドしていません。`;
    case "commit":
      return `${last}違うソース（${versionText(source.currentRef, source.currentCommit)}）です。`;
    case "work-tree":
      return `${last}コミットは同じで、作業ツリーのコミットしていない変更が違います。`;
    case "built-work-tree":
      return `${last}コミットは同じですが、手元の作業ツリーです。コミットしていない変更が入っていることがあります。`;
    case "repository":
      return `${last}コミットも書き換えも同じで、取り出したリポジトリだけが違います。ソースの中身は同じです。`;
    case "edits":
      return `${last}コミットは同じで、${editsText(source)}ここで書き換えると、このトレースのソースをもとにするので、最後のビルドの書き換えは入りません。`;
  }
}

/** 同じコミットに重ねた書き換えの違い。 */
function editsText({ edit, currentEdit }: TraceSource): string {
  if (edit === "") {
    return "そのあとの書き換えが入っています。";
  }
  return currentEdit === "" ? "書き換える前のソースです。" : "書き換えた中身が違います。";
}

/**
 * トレースから開いたソースについて、知らせること。最後のビルドと同じソースで、定義の検索なども使えるなら、何も知らせない。
 */
export function sourceNotices(component: string, page: OpenedSource): SourceNotice[] {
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
  // ライブラリのファイルは参照先のコミットの中身ではないので、どのコミットで開いたかは知らせない。
  const notice = page.library ? undefined : which[source.match];
  const blocked = whyNoNavigation(page);
  return [
    ...(notice ? [notice] : []),
    ...(blocked === undefined
      ? []
      : [
          {
            text: `定義、実装、呼び出し元の検索と、変数や関数の色分けは、${blocked}${page.library ? "" : "ファイルの中身は git の履歴から出しています。"}`,
            warn: true,
          },
        ]),
  ];
}

/**
 * 開いたソースを書き換えられない理由。書き換えられるなら undefined。残したバージョンは最後のビルドのソースに重ねるので、開いた中身と
 * 最後のビルドの中身が、重ねた書き換えのほかにも違うときは止める。ライブラリのファイルは、バージョンに残せないので止める。
 */
export function whyNotEditable(
  component: string,
  { commit, traceSource: source, library }: OpenedSource,
): string | undefined {
  if (library) {
    return `${libraryName(library)}のファイルは、読むだけで、書き換えられません。`;
  }
  if (source?.match !== "different") {
    return undefined;
  }
  const how = `書き換えるには、${component} をこのソースで起動し直すか、いまのビルドで記録したトレースから開いてください。`;
  switch (differenceOf(commit, source)) {
    case "edits":
    case "repository":
      return undefined;
    case "none":
      return `${component} をまだビルドしていないので、ここでは書き換えられません。${component} をこのソースで起動すると、書き換えられます。`;
    case "commit":
    case "work-tree":
    case "built-work-tree":
      return `最後のビルドと違うソースなので、ここでは書き換えられません。${how}`;
  }
}
