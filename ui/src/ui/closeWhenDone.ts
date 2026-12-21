/**
 * 操作の結果 result（成功なら true）を待ち、成功したら close を呼ぶ（モーダルのフォームを、送れたら閉じる）。
 * 結果はそのまま返すので、呼び出し側は失敗したときに入力を残せる（useParsedForm）。
 */
export function closeWhenDone(result: Promise<boolean>, close: () => void): Promise<boolean> {
  return result.then((ok) => {
    if (ok) {
      close();
    }
    return ok;
  });
}
