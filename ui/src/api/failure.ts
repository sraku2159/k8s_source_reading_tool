import { Code, ConnectError } from "@connectrpc/connect";

/** Connect の誤りの種類ごとの、使う人に向けた理由。ページごとに持つ。 */
export type FailureReasons = Partial<Record<Code, string>>;

/**
 * どのページでも同じ理由になる誤りの種類。ページの理由に同じ種類があれば、ページの理由を使う。internal と unknown は、
 * 理由がいろいろなので決めない（バックエンドの文に任せる）。
 */
export const commonReasons: FailureReasons = {
  [Code.Canceled]: "操作が取り消されました",
  [Code.DeadlineExceeded]: "バックエンドから時間内に応答がありませんでした",
  [Code.Unavailable]: "バックエンドにつながりません",
  // 画面の API が permission_denied を返すのは、追跡を権限で断られたときだけ（Issue #480）。
  [Code.PermissionDenied]: "権限が足りず、eBPF の読み込みか uprobe の取り付けを断られました",
};

/** 画面の API が誤りのメタデータで domain の誤りの種類の名前を運ぶ見出し（internal/adapter/internal/connecterr の Header）。 */
export const domainErrorHeader = "Kaidoku-Domain-Error";

/** 誤りが運ぶ domain の誤りの種類の名前（例: tracefs-missing）。載っていなければ undefined。 */
export function domainErrorKind(err: unknown): string | undefined {
  return ConnectError.from(err).metadata.get(domainErrorHeader) ?? undefined;
}

/**
 * ページの理由より先に見分ける domain の誤りの種類。画面の API は failed_precondition に、ページごとの理由
 * （起動のしかたが違う、クラスタが動いていないなど）のほかに、この2つも返す（Issue #480）。種類だけでは分けられないので、
 * 誤りのメタデータの名前で見分ける。
 */
const domainReasons: Readonly<Record<string, string>> = {
  "tracefs-missing": "コンポーネントのコンテナに tracefs がないため、追跡を取り付けられません",
  "trace-finished": "記録はもう終わっています",
};

function reasonFor(e: ConnectError, reasons: FailureReasons): string | undefined {
  const kind = e.metadata.get(domainErrorHeader);
  const known = kind !== null && Object.hasOwn(domainReasons, kind) ? domainReasons[kind] : undefined;
  return known ?? reasons[e.code] ?? commonReasons[e.code];
}

/** Connect の誤りの種類の名前（例: Code.AlreadyExists は already_exists）。 */
export function codeName(code: Code): string {
  return Code[code].replace(/(?<!^)([A-Z])/g, "_$1").toLowerCase();
}

/**
 * 操作 action（例: 送信）に失敗したときの文。誤りに domainReasons、reasons、commonReasons の順に理由があれば添え、種類の名前と
 * バックエンドの文を含める（例: 送信に失敗しました。同じ名前のオブジェクトがすでにあります（already_exists）: ...）。
 */
export function failureMessage(action: string, err: unknown, reasons: FailureReasons = {}): string {
  const e = ConnectError.from(err);
  const reason = reasonFor(e, reasons);
  const head = reason ? `${action}に失敗しました。${reason}` : `${action}に失敗しました`;
  return `${head}（${codeName(e.code)}）: ${e.rawMessage}`;
}

/** 失敗の知らせ。text は使う人に向けた文、detail は元の誤りの文（英語）で、開いたときだけ見せる（ErrorDetail）。なければ空。 */
export interface FailureNotice {
  text: string;
  detail: string;
}

/** 理由の分からない失敗で、元の誤りを見てもらう文。元の誤り（ErrorDetail）と一緒に出す。 */
export const seeOriginal = "原因は「元の誤りを見る」で確かめてください";

/**
 * failureMessage と同じ理由を選び、バックエンドの文を分けて返す。理由が分からなければ、元の誤りを見てもらう文にする。
 */
export function failureNotice(action: string, err: unknown, reasons: FailureReasons = {}): FailureNotice {
  const e = ConnectError.from(err);
  return { text: `${action}に失敗しました。${reasonFor(e, reasons) ?? seeOriginal}。`, detail: e.rawMessage };
}

/** 誤りを、そのまま画面に出す文にする（Error ならその文、ほかは文字列にしたもの）。 */
export function errorText(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}
