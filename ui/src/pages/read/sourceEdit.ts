// 読む画面でソースを書き換えるときの、画面を持たない部分。
import { Code } from "@connectrpc/connect";
import { failureNotice, type FailureNotice } from "../../api/failure";

/**
 * 1つのファイルの書き換え。バージョンを残すたびに base と saved が進む（本人の決まり「変更ごとにバージョンを残す」）。
 * エディタは shown の中身で作り、取り消すと saved の中身で作り直す。
 */
export interface EditSession {
  /** 次のバージョンのもとにするバージョンの ID。空ならコミットのまま。 */
  base: string;
  /** base のバージョンでのこのファイルの中身（最後に残した中身、まだ残していなければ開いたときの中身）。 */
  saved: string;
  /** エディタを作ったときの中身。 */
  shown: string;
  /** エディタの今の中身。エディタを作ってからまだ書き換えていなければ undefined。 */
  draft?: string;
}

/** 開いたファイルの書き換えを始める。base は OpenSourceResponse.edit、content はそのファイルの中身。 */
export function startEdit(base: string, content: string): EditSession {
  return { base, saved: content, shown: content };
}

/** エディタで書き換えた。 */
export function withDraft(session: EditSession, draft: string): EditSession {
  return { ...session, draft };
}

/** エディタの今の中身。 */
export function currentContent(session: EditSession): string {
  return session.draft ?? session.shown;
}

/** まだバージョンに残していない書き換えがあるか。残した中身に戻したら、ない。 */
export function hasUnsaved(session: EditSession): boolean {
  return currentContent(session) !== session.saved;
}

/** まだバージョンに残していない書き換えを取り消し、最後に残した中身に戻す。 */
export function discardUnsaved(session: EditSession): EditSession {
  return { base: session.base, saved: session.saved, shown: session.saved };
}

/** content をバージョン id に残した。id が空なら、コミットのままに戻った。 */
export function savedAs(session: EditSession, id: string, content: string): EditSession {
  return { ...session, base: id, saved: content };
}

/** バージョンを残すのに失敗したときに画面に出す文。 */
export function saveEditNotice(err: unknown): FailureNotice {
  return failureNotice("バージョンを残すの", err, {
    [Code.NotFound]: "まだビルドしていないか、もとにしたバージョンが見つかりません",
  });
}
