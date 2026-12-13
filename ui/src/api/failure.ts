import { Code, ConnectError } from "@connectrpc/connect";

/** Connect の誤りの種類ごとの、使う人に向けた理由。ページごとに持つ。 */
export type FailureReasons = Partial<Record<Code, string>>;

/** Connect の誤りの種類の名前（例: Code.AlreadyExists は already_exists）。 */
export function codeName(code: Code): string {
  return Code[code].replace(/(?<!^)([A-Z])/g, "_$1").toLowerCase();
}

/**
 * 操作 action（例: 送信）に失敗したときの文。誤りの種類に reasons の理由があれば添え、種類の名前とバックエンドの文を
 * 含める（例: 送信に失敗しました。同じ名前のオブジェクトがすでにあります（already_exists）: ...）。
 */
export function failureMessage(action: string, err: unknown, reasons: FailureReasons): string {
  const e = ConnectError.from(err);
  const reason = reasons[e.code];
  const head = reason ? `${action}に失敗しました。${reason}` : `${action}に失敗しました`;
  return `${head}（${codeName(e.code)}）: ${e.rawMessage}`;
}

/** 誤りを、そのまま画面に出す文にする（Error ならその文、ほかは文字列にしたもの）。 */
export function errorText(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}
