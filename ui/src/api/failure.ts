import { Code, ConnectError } from "@connectrpc/connect";

/** Connect のエラーの種類ごとの、使う人に向けた理由。ページごとに持つ。 */
export type FailureReasons = Partial<Record<Code, string>>;

/**
 * どのページでも同じ理由になるエラーの種類。ページの理由に同じ種類があれば、ページの理由を使う。internal と unknown は、
 * 理由がいろいろなので決めない（バックエンドの文に任せる）。
 */
export const commonReasons: FailureReasons = {
  [Code.Canceled]: "操作が取り消されました",
  [Code.DeadlineExceeded]: "バックエンドから時間内に応答がありませんでした",
  [Code.Unavailable]: "バックエンドにつながりません",
  // 画面の API が permission_denied を返すのは、追跡を権限で断られたときだけ（Issue #480）。
  [Code.PermissionDenied]: "権限が足りず、eBPF の読み込みか uprobe のアタッチを断られました",
};

/** 画面の API がエラーのメタデータで domain のエラーの種類の名前を運ぶ見出し（internal/adapter/internal/connecterr の Header）。 */
export const domainErrorHeader = "Kaidoku-Domain-Error";

/** エラーが運ぶ domain のエラーの種類の名前（例: tracefs-missing）。載っていなければ undefined。 */
export function domainErrorKind(err: unknown): string | undefined {
  return ConnectError.from(err).metadata.get(domainErrorHeader) ?? undefined;
}

/**
 * ページの理由より先に見分ける domain のエラーの種類。画面の API は failed_precondition に、ページごとの理由
 * （起動のしかたが違う、クラスタが動いていないなど）のほかに、この2つも返す（Issue #480）。種類だけでは分けられないので、
 * エラーのメタデータの名前で見分ける。
 */
const domainReasons: Readonly<Record<string, string>> = {
  "tracefs-missing": "コンポーネントのコンテナに tracefs がないため、追跡を始められません",
  "trace-finished": "記録はもう終わっています",
};

function reasonFor(e: ConnectError, reasons: FailureReasons): string | undefined {
  const kind = e.metadata.get(domainErrorHeader);
  const known = kind !== null && Object.hasOwn(domainReasons, kind) ? domainReasons[kind] : undefined;
  return known ?? reasons[e.code] ?? commonReasons[e.code];
}

/** 失敗の通知。text は使う人に向けた文、detail は元のエラーの文（英語）で、開いたときだけ見せる（ErrorDetail）。なければ空。 */
export interface FailureNotice {
  text: string;
  detail: string;
}

/** 理由の分からない失敗で、元のエラーを見てもらう文。元のエラー（ErrorDetail）と一緒に出す。 */
export const seeOriginal = "原因は「元のエラーを見る」で確かめてください";

/** text だけの通知。元のエラーがないか、text がすべてを伝えているときに使う。 */
export function plainNotice(text: string): FailureNotice {
  return { text, detail: "" };
}

/** 日本語の理由が分からない失敗の通知。text（例: 起動に失敗しました）に、元のエラー detail を見てもらう文を続ける。detail が空なら
 * 続けない。 */
export function unexplainedNotice(text: string, detail: string): FailureNotice {
  return detail === "" ? plainNotice(`${text}。`) : { text: `${text}。${seeOriginal}。`, detail };
}

/**
 * エラーの理由。エラーに domainReasons、reasons、commonReasons の順に理由があれば、それを返す。なければ undefined。
 */
export function failureReason(err: unknown, reasons: FailureReasons = {}): string | undefined {
  return isUnreachable(err) ? commonReasons[Code.Unavailable] : reasonFor(ConnectError.from(err), reasons);
}

/** 元のエラーの文。Connect のエラーなら、種類の名前を頭に付ける（例: [not_found] no such trace）。 */
export function originalError(err: unknown): string {
  return ConnectError.from(err).message;
}

/**
 * 操作 action（例: 送信）に失敗したときの通知。理由（failureReason）が分からなければ、元のエラーを見てもらう文にする。
 * 例: 「送信に失敗しました。同じ名前のオブジェクトがすでにあります。」
 */
export function failureNotice(action: string, err: unknown, reasons: FailureReasons = {}): FailureNotice {
  const reason = failureReason(err, reasons) ?? seeOriginal;
  return { text: `${action}に失敗しました。${reason}。`, detail: originalError(err) };
}

/** what（例: バージョンの一覧）を読めなかったときの通知。 */
export function readNotice(what: string, err: unknown): FailureNotice {
  const reason = failureReason(err) ?? seeOriginal;
  return { text: `${what}を読めませんでした。${reason}。`, detail: originalError(err) };
}

/** 画面に出す通知を決めてあるエラー。通知を出す所まで、Promise の失敗として運ぶときに投げる。 */
export class FailureError extends Error {
  readonly notice: FailureNotice;

  constructor(notice: FailureNotice) {
    super(notice.text);
    this.name = "FailureError";
    this.notice = notice;
  }
}

/** 操作 action の失敗 err の通知。FailureError なら、運んできた通知をそのまま返す。 */
export function noticeOf(action: string, err: unknown): FailureNotice {
  return err instanceof FailureError ? err.notice : failureNotice(action, err);
}

/**
 * バックエンドが動いていないなどで、応答を受け取れなかったか。ブラウザの fetch は、つながらないと TypeError で失敗し、
 * connect-web はそれを unknown の ConnectError で包む。包まれていない TypeError は画面のコードのエラーなので、含めない。
 */
export function isUnreachable(err: unknown): boolean {
  return err instanceof ConnectError && err.code === Code.Unknown && err.cause instanceof TypeError;
}
