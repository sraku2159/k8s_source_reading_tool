import type { SourceClient } from "../../api/client";
import type { DocPageMatch, DocsSource, FindNameDocsResponse, GetDocPageResponse } from "../../gen/ui/v1/ui_pb";

/*
 * 説明パネルの「使い方」のタブ（0023 の A の案1、#773）の純粋な関数。kubernetes/website の docs から、名前が出てくる
 * ページを並べ、押すとパネルの中で本文を読む。
 */

/** kubernetes/website の英語の docs のページを置くディレクトリ（domain.DocsPagesDir）。 */
export const docsPagesDir = "content/en/docs";

/** 名前が出てくるページを探す要求の答え（FindNameDocs の答え）。 */
export type UsageAnswer = Pick<FindNameDocsResponse, "source" | "name" | "pages">;

/** ページの本文の要求の答え（GetDocPage の答え）。 */
export type DocPageAnswer = Pick<GetDocPageResponse, "source" | "path" | "title" | "markdown" | "link">;

/**
 * 使い方のタブで調べること。key が変わると調べ直す。component は、docs のバージョンを決めるコンポーネント（まだビルドして
 * いないときに名前を出す）。find は FindNameDocs、open は GetDocPage を呼ぶ。使い方のタブを開いたときに初めて調べる。
 */
export interface UsageQuery {
  key: string;
  component: string;
  find: (signal: AbortSignal) => Promise<UsageAnswer>;
  open: (version: string, path: string, signal: AbortSignal) => Promise<DocPageAnswer>;
}

/** FindNameDocs の要求の、何を探すか。 */
export type UsageSubject = NonNullable<Parameters<SourceClient["findNameDocs"]>[0]["subject"]>;

/** sources で subject を探す UsageQuery。 */
export function usageQuery(
  sources: Pick<SourceClient, "findNameDocs" | "getDocPage">,
  key: string,
  component: string,
  subject: UsageSubject,
): UsageQuery {
  return {
    key,
    component,
    find: (signal) => sources.findNameDocs({ subject }, { signal }),
    open: (version, path, signal) => sources.getDocPage({ version, path }, { signal }),
  };
}

/** 一覧に1度に出すページの数。「次の …ページを出す」で増やす。 */
export const usagePageStep = 20;

/** ページのパスの、docs の中での場所（content/en/docs/ を外したもの）。 */
export function docsPlace(path: string): string {
  return path.startsWith(`${docsPagesDir}/`) ? path.slice(docsPagesDir.length + 1) : path;
}

/** 使い方のタブの初めに出す、何を探した結果かの説明。component は、バージョンを決めたコンポーネント。 */
export function usageDescription(component: string, name: string, source: DocsSource | undefined): string {
  const version = source?.version ?? "";
  const branch = source?.branch ?? "";
  const where =
    `${component} を最後にビルドした参照先の Kubernetes のバージョン（${version}）に合わせて、kubernetes/website の ` +
    `${branch} ブランチの docs から、${name} が出てくるページを探した結果です。`;
  const fallback =
    branch !== "" && branch !== `release-${version}`
      ? ` release-${version} ブランチがないので、${branch} を使っています。`
      : "";
  return (
    where +
    fallback +
    ` ${name} そのものを説明するページ（API リファレンス、feature gate のページ、起動オプションの一覧）、題名に ${name} があるページ、${name} が出てくる回数の多いページの順に並べています。` +
    "ページを押すと、このパネルの中で本文を読めます。docs は英語のままです。"
  );
}

/** 一覧の終わりに出す、出していないページの数の説明。 */
export function remainingLabel(shown: number, total: number): string {
  const next = Math.min(usagePageStep, total - shown);
  return `次の ${next} ページを出す（残り ${total - shown} ページ）`;
}

/** 1つのページの、出てくる回数の説明。 */
export function countLabel(page: DocPageMatch): string {
  return page.count === 0 ? "本文には出てきません" : `${page.count} 回出てきます`;
}
