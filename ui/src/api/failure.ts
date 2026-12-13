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
};

/** Connect の誤りの種類の名前（例: Code.AlreadyExists は already_exists）。 */
export function codeName(code: Code): string {
  return Code[code].replace(/(?<!^)([A-Z])/g, "_$1").toLowerCase();
}

/**
 * 操作 action（例: 送信）に失敗したときの文。誤りの種類に reasons か commonReasons の理由があれば添え、種類の名前と
 * バックエンドの文を含める（例: 送信に失敗しました。同じ名前のオブジェクトがすでにあります（already_exists）: ...）。
 */
export function failureMessage(action: string, err: unknown, reasons: FailureReasons = {}): string {
  const e = ConnectError.from(err);
  const reason = reasons[e.code] ?? commonReasons[e.code];
  const head = reason ? `${action}に失敗しました。${reason}` : `${action}に失敗しました`;
  return `${head}（${codeName(e.code)}）: ${e.rawMessage}`;
}

/** 誤りを、そのまま画面に出す文にする（Error ならその文、ほかは文字列にしたもの）。 */
export function errorText(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}
